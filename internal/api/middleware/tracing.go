package middleware

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/relayx/internal/observability"
)

// TracingMiddleware creates OpenTelemetry tracing middleware for Gin
func TracingMiddleware(serviceName string) gin.HandlerFunc {
	return otelgin.Middleware(serviceName)
}

// EnhancedTracingMiddleware adds custom attributes to spans
func EnhancedTracingMiddleware() gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		span := trace.SpanFromContext(c.Request.Context())
		if span.IsRecording() {
			// Add custom attributes
			span.SetAttributes(
				observability.AttrServiceComponent.String(observability.ComponentManagement),
				observability.AttrHTTPMethod.String(c.Request.Method),
				observability.AttrHTTPURL.String(c.Request.URL.Path),
			)

			// Add tenant ID if available
			if tenantID := c.GetString("tenant_id"); tenantID != "" {
				span.SetAttributes(observability.AttrTenantID.String(tenantID))
			}

			// Add user agent
			if userAgent := c.GetHeader("User-Agent"); userAgent != "" {
				span.SetAttributes(observability.AttrHTTPUserAgent.String(userAgent))
			}
		}

		c.Next()

		// Add response status code after processing
		if span.IsRecording() {
			span.SetAttributes(
				observability.AttrHTTPStatusCode.Int(c.Writer.Status()),
			)

			// Record error if status indicates failure
			if c.Writer.Status() >= 400 {
				span.SetStatus(codes.Error, "HTTP "+strconv.Itoa(c.Writer.Status()))
			}
		}
	})
}
