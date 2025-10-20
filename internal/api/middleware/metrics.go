package middleware

import (
	"time"

	"github.com/gin-gonic/gin"

	"github.com/relayx/internal/observability"
)

// MetricsMiddleware creates middleware for HTTP metrics collection
func MetricsMiddleware() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		start := time.Now()

		// Process request
		c.Next()

		// Record metrics
		duration := time.Since(start)
		path := c.FullPath()
		if path == "" {
			path = c.Request.URL.Path
		}

		observability.RecordHTTPRequest(
			c.Request.Context(),
			c.Request.Method,
			path,
			c.Writer.Status(),
			duration,
		)
	})
}

// DetailedMetricsMiddleware creates middleware with more detailed HTTP metrics
func DetailedMetricsMiddleware() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		start := time.Now()

		// Process request
		c.Next()

		// Record detailed metrics
		duration := time.Since(start)
		path := c.FullPath()
		if path == "" {
			path = c.Request.URL.Path
		}

		// Get tenant ID if available
		tenantID := c.GetString("tenant_id")
		if tenantID == "" {
			tenantID = "unknown"
		}

		// Record HTTP request
		observability.RecordHTTPRequest(
			c.Request.Context(),
			c.Request.Method,
			path,
			c.Writer.Status(),
			duration,
		)

		// Record additional context-specific metrics
		if eventID := c.GetString("event_id"); eventID != "" {
			// This is an event-related request
			observability.AddSpanEvent(c.Request.Context(), "http.event_request",
				observability.AttrEventID.String(eventID),
				observability.AttrTenantID.String(tenantID),
			)
		}

		if endpointID := c.GetString("endpoint_id"); endpointID != "" {
			// This is an endpoint-related request
			observability.AddSpanEvent(c.Request.Context(), "http.endpoint_request",
				observability.AttrEndpointID.String(endpointID),
				observability.AttrTenantID.String(tenantID),
			)
		}
	})
}

// StatusCodeClassifier classifies HTTP status codes for metrics
func StatusCodeClassifier(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return "2xx"
	case statusCode >= 300 && statusCode < 400:
		return "3xx"
	case statusCode >= 400 && statusCode < 500:
		return "4xx"
	case statusCode >= 500:
		return "5xx"
	default:
		return "unknown"
	}
}
