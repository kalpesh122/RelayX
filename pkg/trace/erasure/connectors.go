package erasure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"text/template"
	"time"

	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"

	"github.com/relayx/backend/pkg/trace/vendors"
)

var connectorTracer = otel.Tracer("trace/erasure/connectors")

// ConnectorResult represents the result of an erasure attempt
type ConnectorResult struct {
	Status      string                 // completed, not_found, exception
	ReceiptRef  map[string]interface{} // Receipt/proof data
	Error       string                 // Error message if failed
}

// Connector interface for different erasure APIs
type Connector interface {
	Delete(ctx context.Context, campaignID string, vendorID string, identityToken []byte) ConnectorResult
}

// ConnectorFactory creates connectors based on vendor configuration
type ConnectorFactory struct {
	httpClient *http.Client
	registry   *vendors.Registry
}

// NewConnectorFactory creates a new connector factory
func NewConnectorFactory(registry *vendors.Registry) *ConnectorFactory {
	return &ConnectorFactory{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        100,
				MaxIdleConnsPerHost: 10,
				IdleConnTimeout:     90 * time.Second,
			},
		},
		registry: registry,
	}
}

// GetConnector returns a connector for the specified vendor
func (f *ConnectorFactory) GetConnector(ctx context.Context, vendorID string) (Connector, error) {
	vendor, err := f.registry.GetVendor(ctx, vendorID)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to get vendor %s", vendorID)
	}

	switch vendor.ErasureAPIKind {
	case "http_template":
		return NewHTTPTemplateConnector(f.httpClient, vendor), nil
	case "webhook":
		return NewWebhookConnector(f.httpClient, vendor), nil
	case "noop":
		return NewNoopConnector(vendor), nil
	default:
		return nil, fmt.Errorf("unsupported connector type: %s", vendor.ErasureAPIKind)
	}
}

// HTTPTemplateConnector handles erasure via templated HTTP requests
type HTTPTemplateConnector struct {
	client *http.Client
	vendor *vendors.Vendor
	config HTTPTemplateConfig
}

// HTTPTemplateConfig represents HTTP template configuration
type HTTPTemplateConfig struct {
	Method       string            `json:"method"`
	URL          string            `json:"url"`
	Headers      map[string]string `json:"headers"`
	BodyTemplate string            `json:"body_template"`
	AuthType     string            `json:"auth_type"` // bearer, basic, api_key
	AuthConfig   map[string]string `json:"auth_config"`
}

// NewHTTPTemplateConnector creates a new HTTP template connector
func NewHTTPTemplateConnector(client *http.Client, vendor *vendors.Vendor) *HTTPTemplateConnector {
	var config HTTPTemplateConfig
	if configData, err := json.Marshal(vendor.AuthConfig); err == nil {
		json.Unmarshal(configData, &config)
	}

	// Set defaults
	if config.Method == "" {
		config.Method = "POST"
	}
	if config.URL == "" {
		config.URL = "https://api.example.com/erasure"
	}

	return &HTTPTemplateConnector{
		client: client,
		vendor: vendor,
		config: config,
	}
}

// Delete performs erasure via HTTP template
func (c *HTTPTemplateConnector) Delete(ctx context.Context, campaignID, vendorID string, identityToken []byte) ConnectorResult {
	ctx, span := connectorTracer.Start(ctx, "http_template_delete")
	defer span.End()

	span.SetAttributes(
		attribute.String("vendor_id", vendorID),
		attribute.String("campaign_id", campaignID),
		attribute.String("connector_type", "http_template"),
	)

	// Prepare template variables
	vars := map[string]interface{}{
		"CampaignID":    campaignID,
		"VendorID":      vendorID,
		"IdentityToken": fmt.Sprintf("%x", identityToken), // Hex encode token
		"Timestamp":     time.Now().Unix(),
	}

	// Render body template
	body, err := c.renderTemplate(c.config.BodyTemplate, vars)
	if err != nil {
		span.RecordError(err)
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("template rendering failed: %v", err),
		}
	}

	// Create request
	req, err := http.NewRequestWithContext(ctx, c.config.Method, c.config.URL, bytes.NewReader(body))
	if err != nil {
		span.RecordError(err)
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("request creation failed: %v", err),
		}
	}

	// Set headers
	for key, value := range c.config.Headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "RelayX-TraceGraph/1.0")

	// Add authentication
	c.addAuth(req, vars)

	// Execute request
	resp, err := c.client.Do(req)
	if err != nil {
		span.RecordError(err)
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("HTTP request failed: %v", err),
		}
	}
	defer resp.Body.Close()

	// Read response
	respBody, _ := io.ReadAll(resp.Body)
	
	span.SetAttributes(
		attribute.Int("response_status", resp.StatusCode),
		attribute.Int("response_size", len(respBody)),
	)

	// Parse response
	receiptRef := map[string]interface{}{
		"campaign_id":     campaignID,
		"vendor_id":       vendorID,
		"status_code":     resp.StatusCode,
		"timestamp":       time.Now().Unix(),
		"response_length": len(respBody),
	}

	// Determine status based on response
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return ConnectorResult{
			Status:     "completed",
			ReceiptRef: receiptRef,
		}
	case resp.StatusCode == 404:
		return ConnectorResult{
			Status:     "not_found",
			ReceiptRef: receiptRef,
		}
	default:
		return ConnectorResult{
			Status:     "exception",
			ReceiptRef: receiptRef,
			Error:      fmt.Sprintf("HTTP %d: %s", resp.StatusCode, string(respBody)),
		}
	}
}

// renderTemplate renders a template with variables
func (c *HTTPTemplateConnector) renderTemplate(templateStr string, vars map[string]interface{}) ([]byte, error) {
	if templateStr == "" {
		// Default template
		templateStr = `{"identity_token": "{{.IdentityToken}}", "campaign_id": "{{.CampaignID}}"}`
	}

	tmpl, err := template.New("erasure").Parse(templateStr)
	if err != nil {
		return nil, err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, vars); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// addAuth adds authentication to the request
func (c *HTTPTemplateConnector) addAuth(req *http.Request, vars map[string]interface{}) {
	switch c.config.AuthType {
	case "bearer":
		if token := c.config.AuthConfig["token"]; token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	case "basic":
		if username := c.config.AuthConfig["username"]; username != "" {
			if password := c.config.AuthConfig["password"]; password != "" {
				req.SetBasicAuth(username, password)
			}
		}
	case "api_key":
		if key := c.config.AuthConfig["key"]; key != "" {
			if header := c.config.AuthConfig["header"]; header != "" {
				req.Header.Set(header, key)
			} else {
				req.Header.Set("X-API-Key", key)
			}
		}
	}
}

// WebhookConnector handles erasure via webhook POST
type WebhookConnector struct {
	client *http.Client
	vendor *vendors.Vendor
	config WebhookConfig
}

// WebhookConfig represents webhook configuration
type WebhookConfig struct {
	URL    string            `json:"url"`
	Secret string            `json:"secret"`
	Headers map[string]string `json:"headers"`
}

// NewWebhookConnector creates a new webhook connector
func NewWebhookConnector(client *http.Client, vendor *vendors.Vendor) *WebhookConnector {
	var config WebhookConfig
	if configData, err := json.Marshal(vendor.AuthConfig); err == nil {
		json.Unmarshal(configData, &config)
	}

	return &WebhookConnector{
		client: client,
		vendor: vendor,
		config: config,
	}
}

// Delete performs erasure via webhook
func (c *WebhookConnector) Delete(ctx context.Context, campaignID, vendorID string, identityToken []byte) ConnectorResult {
	ctx, span := connectorTracer.Start(ctx, "webhook_delete")
	defer span.End()

	span.SetAttributes(
		attribute.String("vendor_id", vendorID),
		attribute.String("campaign_id", campaignID),
		attribute.String("connector_type", "webhook"),
	)

	payload := map[string]interface{}{
		"type":           "erasure_request",
		"campaign_id":    campaignID,
		"vendor_id":      vendorID,
		"identity_token": fmt.Sprintf("%x", identityToken),
		"timestamp":      time.Now().Unix(),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("payload marshaling failed: %v", err),
		}
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.config.URL, bytes.NewReader(body))
	if err != nil {
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("request creation failed: %v", err),
		}
	}

	// Set headers
	for key, value := range c.config.Headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "RelayX-TraceGraph/1.0")

	// Add webhook signature if secret is configured
	if c.config.Secret != "" {
		// In production, would implement HMAC signature
		req.Header.Set("X-TraceGraph-Signature", "placeholder")
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return ConnectorResult{
			Status: "exception",
			Error:  fmt.Sprintf("webhook request failed: %v", err),
		}
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	receiptRef := map[string]interface{}{
		"campaign_id":     campaignID,
		"vendor_id":       vendorID,
		"webhook_url":     c.config.URL,
		"status_code":     resp.StatusCode,
		"timestamp":       time.Now().Unix(),
	}

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return ConnectorResult{
			Status:     "completed",
			ReceiptRef: receiptRef,
		}
	case resp.StatusCode == 404:
		return ConnectorResult{
			Status:     "not_found",
			ReceiptRef: receiptRef,
		}
	default:
		return ConnectorResult{
			Status:     "exception",
			ReceiptRef: receiptRef,
			Error:      fmt.Sprintf("webhook failed: HTTP %d", resp.StatusCode),
		}
	}
}

// NoopConnector always returns completed status (for testing)
type NoopConnector struct {
	vendor *vendors.Vendor
}

// NewNoopConnector creates a new noop connector
func NewNoopConnector(vendor *vendors.Vendor) *NoopConnector {
	return &NoopConnector{
		vendor: vendor,
	}
}

// Delete always returns completed status
func (c *NoopConnector) Delete(ctx context.Context, campaignID, vendorID string, identityToken []byte) ConnectorResult {
	ctx, span := connectorTracer.Start(ctx, "noop_delete")
	defer span.End()

	span.SetAttributes(
		attribute.String("vendor_id", vendorID),
		attribute.String("campaign_id", campaignID),
		attribute.String("connector_type", "noop"),
	)

	// Simulate some processing time
	time.Sleep(100 * time.Millisecond)

	return ConnectorResult{
		Status: "completed",
		ReceiptRef: map[string]interface{}{
			"campaign_id": campaignID,
			"vendor_id":   vendorID,
			"connector":   "noop",
			"timestamp":   time.Now().Unix(),
		},
	}
}

// RetryableConnector wraps any connector with retry logic
type RetryableConnector struct {
	inner      Connector
	maxRetries int
	backoff    []time.Duration
}

// NewRetryableConnector creates a retryable connector wrapper
func NewRetryableConnector(inner Connector, maxRetries int, backoff []time.Duration) *RetryableConnector {
	if len(backoff) == 0 {
		backoff = []time.Duration{200 * time.Millisecond, 2 * time.Second, 5 * time.Second}
	}

	return &RetryableConnector{
		inner:      inner,
		maxRetries: maxRetries,
		backoff:    backoff,
	}
}

// Delete performs deletion with retry logic
func (c *RetryableConnector) Delete(ctx context.Context, campaignID, vendorID string, identityToken []byte) ConnectorResult {
	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		result := c.inner.Delete(ctx, campaignID, vendorID, identityToken)

		// Don't retry on success or not_found
		if result.Status == "completed" || result.Status == "not_found" {
			return result
		}

		// Don't retry on final attempt
		if attempt == c.maxRetries {
			return result
		}

		// Wait before retry
		backoffIndex := attempt
		if backoffIndex >= len(c.backoff) {
			backoffIndex = len(c.backoff) - 1
		}

		select {
		case <-ctx.Done():
			return ConnectorResult{
				Status: "exception",
				Error:  "context canceled during retry",
			}
		case <-time.After(c.backoff[backoffIndex]):
			// Continue to next attempt
		}
	}

	// Should never reach here
	return ConnectorResult{
		Status: "exception",
		Error:  "max retries exceeded",
	}
}