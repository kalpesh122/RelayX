package delivery

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/pkg/crypto"
	"github.com/relayx/pkg/types"
)

// WebhookClient handles HTTP delivery to webhook endpoints
type WebhookClient struct {
	httpClient *http.Client
	config     *ClientConfig
}

// ClientConfig contains HTTP client configuration
type ClientConfig struct {
	DefaultTimeout        time.Duration `json:"default_timeout"`
	MaxTimeout            time.Duration `json:"max_timeout"`
	MaxIdleConns          int           `json:"max_idle_conns"`
	MaxConnsPerHost       int           `json:"max_conns_per_host"`
	IdleConnTimeout       time.Duration `json:"idle_conn_timeout"`
	TLSHandshakeTimeout   time.Duration `json:"tls_handshake_timeout"`
	ResponseHeaderTimeout time.Duration `json:"response_header_timeout"`
	FollowRedirects       bool          `json:"follow_redirects"`
	MaxRedirects          int           `json:"max_redirects"`
	InsecureSkipVerify    bool          `json:"insecure_skip_verify"`
	UserAgent             string        `json:"user_agent"`
}

// DefaultClientConfig returns default HTTP client configuration
func DefaultClientConfig() *ClientConfig {
	return &ClientConfig{
		DefaultTimeout:        30 * time.Second,
		MaxTimeout:            120 * time.Second,
		MaxIdleConns:          100,
		MaxConnsPerHost:       10,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		FollowRedirects:       true,
		MaxRedirects:          3,
		InsecureSkipVerify:    false,
		UserAgent:             "RelayX/1.0 (+https://relayx.io/docs/webhooks)",
	}
}

// NewWebhookClient creates a new webhook HTTP client
func NewWebhookClient(config *ClientConfig) *WebhookClient {
	if config == nil {
		config = DefaultClientConfig()
	}

	// Create custom transport for connection pooling and timeouts
	transport := &http.Transport{
		Dial: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).Dial,
		TLSHandshakeTimeout:   config.TLSHandshakeTimeout,
		ResponseHeaderTimeout: config.ResponseHeaderTimeout,
		MaxIdleConns:          config.MaxIdleConns,
		MaxIdleConnsPerHost:   config.MaxConnsPerHost,
		IdleConnTimeout:       config.IdleConnTimeout,
		DisableKeepAlives:     false,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: config.InsecureSkipVerify,
		},
	}

	// Create HTTP client with custom check redirect function
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   config.DefaultTimeout,
	}

	if !config.FollowRedirects {
		httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	} else if config.MaxRedirects > 0 {
		httpClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= config.MaxRedirects {
				return fmt.Errorf("stopped after %d redirects", config.MaxRedirects)
			}
			return nil
		}
	}

	return &WebhookClient{
		httpClient: httpClient,
		config:     config,
	}
}

// DeliveryRequest represents a webhook delivery request
type DeliveryRequest struct {
	Endpoint     *types.Endpoint        `json:"endpoint"`
	Event        *types.Event           `json:"event"`
	Subscription *types.Subscription    `json:"subscription"`
	Payload      map[string]interface{} `json:"payload"`
	AttemptID    string                 `json:"attempt_id"`
	AttemptNo    int                    `json:"attempt_no"`
}

// DeliveryResult represents the result of a webhook delivery
type DeliveryResult struct {
	Success      bool           `json:"success"`
	StatusCode   int            `json:"status_code"`
	ResponseBody string         `json:"response_body,omitempty"`
	Headers      http.Header    `json:"headers,omitempty"`
	Duration     time.Duration  `json:"duration"`
	Error        string         `json:"error,omitempty"`
	ErrorType    string         `json:"error_type,omitempty"`
	RetryAfter   *time.Duration `json:"retry_after,omitempty"`
}

// DeliverWebhook delivers a webhook to an endpoint
func (wc *WebhookClient) DeliverWebhook(ctx context.Context, req *DeliveryRequest) (*DeliveryResult, error) {
	ctx, span := observability.TraceDeliveryOperation(ctx, "delivery.webhook", req.AttemptNo, req.Endpoint.ID)
	defer span.End()

	// Add delivery context to span
	observability.SetSpanAttributes(ctx,
		observability.AttrTenantID.String(req.Event.TenantID),
		observability.AttrEventID.String(req.Event.ID),
		observability.AttrSubscriptionID.String(req.Subscription.ID),
		observability.AttrEndpointURL.String(req.Endpoint.URL),
	)

	logger := observability.GetLogger(ctx)
	startTime := time.Now()

	// Validate request
	if err := wc.validateRequest(req); err != nil {
		return &DeliveryResult{
			Success:   false,
			Error:     err.Error(),
			ErrorType: "validation_error",
			Duration:  time.Since(startTime),
		}, nil
	}

	logger.Info("Starting webhook delivery",
		"endpoint_id", req.Endpoint.ID,
		"event_id", req.Event.ID,
		"attempt", req.AttemptNo,
		"url", req.Endpoint.URL,
	)

	// Prepare HTTP request
	httpReq, err := wc.prepareHTTPRequest(ctx, req)
	if err != nil {
		return &DeliveryResult{
			Success:   false,
			Error:     fmt.Sprintf("failed to prepare request: %v", err),
			ErrorType: "request_preparation_error",
			Duration:  time.Since(startTime),
		}, nil
	}

	// Set timeout from endpoint configuration
	timeout := time.Duration(req.Endpoint.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = wc.config.DefaultTimeout
	} else if timeout > wc.config.MaxTimeout {
		timeout = wc.config.MaxTimeout
	}

	// Create context with timeout
	deliveryCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpReq = httpReq.WithContext(deliveryCtx)

	// Execute HTTP request
	resp, err := wc.httpClient.Do(httpReq)
	duration := time.Since(startTime)

	if err != nil {
		return wc.handleRequestError(err, duration), nil
	}
	defer resp.Body.Close()

	// Read response body (limited to prevent memory issues)
	bodyReader := io.LimitReader(resp.Body, 64*1024) // 64KB limit
	respBody, err := io.ReadAll(bodyReader)
	if err != nil {
		logger.Warn("Failed to read response body", "error", err)
		respBody = []byte("failed to read response body")
	}

	result := &DeliveryResult{
		Success:      wc.isSuccessStatusCode(resp.StatusCode),
		StatusCode:   resp.StatusCode,
		ResponseBody: string(respBody),
		Headers:      resp.Header,
		Duration:     duration,
	}

	// Check for Retry-After header
	if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
		if seconds, err := strconv.Atoi(retryAfter); err == nil {
			duration := time.Duration(seconds) * time.Second
			result.RetryAfter = &duration
		}
	}

	// Set error details for failed requests
	if !result.Success {
		result.Error = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, http.StatusText(resp.StatusCode))
		result.ErrorType = wc.classifyHTTPError(resp.StatusCode)
	}

	logger.Info("Webhook delivery completed",
		"endpoint_id", req.Endpoint.ID,
		"event_id", req.Event.ID,
		"success", result.Success,
		"status_code", result.StatusCode,
		"duration", result.Duration,
	)

	return result, nil
}

// validateRequest validates the delivery request
func (wc *WebhookClient) validateRequest(req *DeliveryRequest) error {
	if req == nil {
		return fmt.Errorf("request cannot be nil")
	}
	if req.Endpoint == nil {
		return fmt.Errorf("endpoint cannot be nil")
	}
	if req.Event == nil {
		return fmt.Errorf("event cannot be nil")
	}
	if req.Payload == nil {
		return fmt.Errorf("payload cannot be nil")
	}
	if req.Endpoint.URL == "" {
		return fmt.Errorf("endpoint URL cannot be empty")
	}
	return nil
}

// prepareHTTPRequest creates the HTTP request with proper headers and signing
func (wc *WebhookClient) prepareHTTPRequest(ctx context.Context, req *DeliveryRequest) (*http.Request, error) {
	// Serialize payload to JSON
	payloadBytes, err := json.Marshal(req.Payload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal payload: %w", err)
	}

	// Create HTTP request
	httpReq, err := http.NewRequestWithContext(ctx, "POST", req.Endpoint.URL, bytes.NewReader(payloadBytes))
	if err != nil {
		return nil, fmt.Errorf("failed to create HTTP request: %w", err)
	}

	// Set standard headers
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", wc.config.UserAgent)
	httpReq.Header.Set("X-RelayX-Event-ID", req.Event.ID)
	httpReq.Header.Set("X-RelayX-Event-Type", req.Event.Type)
	httpReq.Header.Set("X-RelayX-Attempt", strconv.Itoa(req.AttemptNo))
	httpReq.Header.Set("X-RelayX-Timestamp", strconv.FormatInt(time.Now().Unix(), 10))

	if req.Event.Source != "" {
		httpReq.Header.Set("X-RelayX-Event-Source", req.Event.Source)
	}

	if req.AttemptID != "" {
		httpReq.Header.Set("X-RelayX-Attempt-ID", req.AttemptID)
	}

	// Add webhook signature if endpoint has a secret
	if err := wc.addWebhookSignature(httpReq, payloadBytes, req.Endpoint); err != nil {
		return nil, fmt.Errorf("failed to add webhook signature: %w", err)
	}

	// Add custom authentication if configured
	if err := wc.addAuthentication(httpReq, req.Endpoint); err != nil {
		return nil, fmt.Errorf("failed to add authentication: %w", err)
	}

	return httpReq, nil
}

// addWebhookSignature adds HMAC signature header if endpoint has a secret
func (wc *WebhookClient) addWebhookSignature(httpReq *http.Request, payload []byte, endpoint *types.Endpoint) error {
	// TODO: In a real implementation, we would fetch the current secret version from the database
	// For now, we'll use a mock secret - this should be replaced with actual secret management
	if endpoint.AuthType == "webhook_secret" || endpoint.AuthConfig != nil {
		// This is a simplified version - in production you'd fetch the actual secret
		secret := []byte("mock_webhook_secret") // This should come from secret_versions table

		timestamp := time.Now().Unix()
		signature, err := crypto.SignPayload(payload, secret, timestamp)
		if err != nil {
			return fmt.Errorf("failed to sign payload: %w", err)
		}

		// Set signature header in RelayX format
		sigHeader := crypto.BuildWebhookSignature("v1", timestamp, signature)
		httpReq.Header.Set("X-RelayX-Signature", sigHeader)
	}

	return nil
}

// addAuthentication adds authentication headers based on endpoint configuration
func (wc *WebhookClient) addAuthentication(httpReq *http.Request, endpoint *types.Endpoint) error {
	if endpoint.AuthConfig == nil || len(endpoint.AuthConfig) == 0 {
		return nil
	}

	var authConfig map[string]interface{}
	if err := json.Unmarshal(endpoint.AuthConfig, &authConfig); err != nil {
		return fmt.Errorf("failed to parse auth config: %w", err)
	}

	switch endpoint.AuthType {
	case "basic":
		if username, ok := authConfig["username"].(string); ok {
			if password, ok := authConfig["password"].(string); ok {
				httpReq.SetBasicAuth(username, password)
			}
		}

	case "bearer":
		if token, ok := authConfig["token"].(string); ok {
			httpReq.Header.Set("Authorization", "Bearer "+token)
		}

	case "headers":
		if headers, ok := authConfig["headers"].(map[string]interface{}); ok {
			for key, value := range headers {
				if strValue, ok := value.(string); ok {
					httpReq.Header.Set(key, strValue)
				}
			}
		}
	}

	return nil
}

// handleRequestError handles HTTP request errors and classifies them
func (wc *WebhookClient) handleRequestError(err error, duration time.Duration) *DeliveryResult {
	result := &DeliveryResult{
		Success:  false,
		Error:    err.Error(),
		Duration: duration,
	}

	// Classify error type for retry logic
	errStr := err.Error()
	switch {
	case strings.Contains(errStr, "context deadline exceeded"):
		result.ErrorType = "timeout"
	case strings.Contains(errStr, "connection refused"):
		result.ErrorType = "connection_refused"
	case strings.Contains(errStr, "no such host"):
		result.ErrorType = "dns_error"
	case strings.Contains(errStr, "certificate"):
		result.ErrorType = "tls_error"
	case strings.Contains(errStr, "network"):
		result.ErrorType = "network_error"
	default:
		result.ErrorType = "unknown_error"
	}

	return result
}

// isSuccessStatusCode determines if an HTTP status code represents success
func (wc *WebhookClient) isSuccessStatusCode(statusCode int) bool {
	return statusCode >= 200 && statusCode < 300
}

// classifyHTTPError classifies HTTP status codes for retry logic
func (wc *WebhookClient) classifyHTTPError(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return "success"
	case statusCode >= 300 && statusCode < 400:
		return "redirect_error"
	case statusCode == 400:
		return "bad_request"
	case statusCode == 401:
		return "unauthorized"
	case statusCode == 403:
		return "forbidden"
	case statusCode == 404:
		return "not_found"
	case statusCode == 408:
		return "request_timeout"
	case statusCode == 409:
		return "conflict"
	case statusCode == 410:
		return "gone"
	case statusCode == 413:
		return "payload_too_large"
	case statusCode == 415:
		return "unsupported_media_type"
	case statusCode == 422:
		return "unprocessable_entity"
	case statusCode == 429:
		return "rate_limited"
	case statusCode >= 400 && statusCode < 500:
		return "client_error"
	case statusCode == 500:
		return "internal_server_error"
	case statusCode == 502:
		return "bad_gateway"
	case statusCode == 503:
		return "service_unavailable"
	case statusCode == 504:
		return "gateway_timeout"
	case statusCode >= 500 && statusCode < 600:
		return "server_error"
	default:
		return "unknown_error"
	}
}

// IsRetryableError determines if an error should trigger a retry
func (wc *WebhookClient) IsRetryableError(result *DeliveryResult) bool {
	if result.Success {
		return false
	}

	// Check for specific non-retryable client errors
	nonRetryableErrors := map[string]bool{
		"bad_request":            true,
		"unauthorized":           true,
		"forbidden":              true,
		"not_found":              true,
		"gone":                   true,
		"payload_too_large":      true,
		"unsupported_media_type": true,
		"unprocessable_entity":   true,
	}

	if nonRetryableErrors[result.ErrorType] {
		return false
	}

	// Retry server errors, timeouts, and network issues
	retryableErrors := map[string]bool{
		"timeout":               true,
		"connection_refused":    true,
		"network_error":         true,
		"internal_server_error": true,
		"bad_gateway":           true,
		"service_unavailable":   true,
		"gateway_timeout":       true,
		"server_error":          true,
		"rate_limited":          true,
	}

	return retryableErrors[result.ErrorType]
}

// GetRetryDelay calculates retry delay based on error type and Retry-After header
func (wc *WebhookClient) GetRetryDelay(result *DeliveryResult, baseDelay time.Duration) time.Duration {
	// Use Retry-After header if present
	if result.RetryAfter != nil {
		return *result.RetryAfter
	}

	// Apply different delays based on error type
	switch result.ErrorType {
	case "rate_limited":
		return baseDelay * 2 // Double delay for rate limiting
	case "service_unavailable", "bad_gateway":
		return baseDelay * 3 // Triple delay for server issues
	case "timeout":
		return baseDelay / 2 // Shorter delay for timeouts
	default:
		return baseDelay
	}
}

// Close cleanly shuts down the webhook client
func (wc *WebhookClient) Close() error {
	if transport, ok := wc.httpClient.Transport.(*http.Transport); ok {
		transport.CloseIdleConnections()
	}
	return nil
}

// GetConnectionStats returns HTTP client connection statistics
func (wc *WebhookClient) GetConnectionStats() map[string]interface{} {
	// Note: Go's standard http.Client doesn't expose detailed connection stats
	// In a production system, you might want to use a custom transport that tracks these
	return map[string]interface{}{
		"user_agent":         wc.config.UserAgent,
		"default_timeout":    wc.config.DefaultTimeout.String(),
		"max_idle_conns":     wc.config.MaxIdleConns,
		"max_conns_per_host": wc.config.MaxConnsPerHost,
	}
}
