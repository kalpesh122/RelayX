package delivery

import (
	"fmt"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/relayx/internal/observability"
)

// TracedHTTPClient wraps HTTP client with OpenTelemetry tracing
type TracedHTTPClient struct {
	client *http.Client
}

// NewTracedHTTPClient creates a new HTTP client with tracing
func NewTracedHTTPClient(config *ClientConfig) *TracedHTTPClient {
	// Create transport with tracing
	transport := &http.Transport{
		MaxIdleConns:        config.MaxIdleConns,
		MaxConnsPerHost:     config.MaxConnsPerHost,
		IdleConnTimeout:     config.IdleConnTimeout,
		TLSHandshakeTimeout: config.TLSHandshakeTimeout,
		DisableKeepAlives:   false,
	}

	// Wrap transport with OpenTelemetry
	tracedTransport := otelhttp.NewTransport(
		transport,
		otelhttp.WithSpanNameFormatter(func(operation string, r *http.Request) string {
			return "http.client." + r.Method
		}),
	)

	client := &http.Client{
		Transport: tracedTransport,
		Timeout:   config.DefaultTimeout,
	}

	// Add redirect handling if configured
	if !config.FollowRedirects {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		}
	} else if config.MaxRedirects > 0 {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= config.MaxRedirects {
				return fmt.Errorf("stopped after %d redirects", config.MaxRedirects)
			}
			return nil
		}
	}

	return &TracedHTTPClient{
		client: client,
	}
}

// Do executes HTTP request with enhanced tracing
func (tc *TracedHTTPClient) Do(req *http.Request) (*http.Response, error) {
	// Get span from context (should be created by otelhttp.NewTransport)
	span := trace.SpanFromContext(req.Context())
	if span.IsRecording() {
		// Add webhook-specific attributes
		span.SetAttributes(
			observability.AttrServiceComponent.String(observability.ComponentDelivery),
			observability.AttrHTTPMethod.String(req.Method),
			observability.AttrHTTPURL.String(req.URL.String()),
		)

		// Add content type if present
		if contentType := req.Header.Get("Content-Type"); contentType != "" {
			span.SetAttributes(attribute.String("http.request.content_type", contentType))
		}

		// Add content length
		if req.ContentLength > 0 {
			span.SetAttributes(attribute.Int64("http.request.content_length", req.ContentLength))
		}
	}

	start := time.Now()
	resp, err := tc.client.Do(req)
	duration := time.Since(start)

	// Add response attributes
	if span.IsRecording() {
		span.SetAttributes(
			observability.AttrDeliveryLatency.Int64(duration.Milliseconds()),
		)

		if resp != nil {
			span.SetAttributes(
				observability.AttrHTTPStatusCode.Int(resp.StatusCode),
			)

			if contentType := resp.Header.Get("Content-Type"); contentType != "" {
				span.SetAttributes(attribute.String("http.response.content_type", contentType))
			}

			if resp.ContentLength > 0 {
				span.SetAttributes(attribute.Int64("http.response.content_length", resp.ContentLength))
			}
		}

		if err != nil {
			observability.SetSpanError(req.Context(), err)
		}
	}

	return resp, err
}

// SetTimeout sets request timeout for the client
func (tc *TracedHTTPClient) SetTimeout(timeout time.Duration) {
	tc.client.Timeout = timeout
}
