package observability

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel/trace"
)

// =============================================================================
// Logger Configuration
// =============================================================================

// NewLogger creates a new structured logger with the specified log level
func NewLogger(level string) *slog.Logger {
	logLevel := parseLogLevel(level)
	writer := getLogWriter()
	handler := createLogHandler(logLevel, writer)

	return slog.New(handler)
}

// parseLogLevel converts a string log level to slog.Level
func parseLogLevel(level string) slog.Level {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

// getLogWriter determines the appropriate output writer for logs
func getLogWriter() io.Writer {
	// For now, always use stdout
	// In the future, this could support file output, syslog, etc.
	return os.Stdout
}

// createLogHandler creates a slog handler with custom formatting options
func createLogHandler(level slog.Level, writer io.Writer) slog.Handler {
	opts := &slog.HandlerOptions{
		Level: level,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			return customizeLogAttribute(a)
		},
	}

	// Determine format based on environment variable
	if os.Getenv("LOG_FORMAT") == "text" {
		return slog.NewTextHandler(writer, opts)
	}

	// Default to JSON format
	return slog.NewJSONHandler(writer, opts)
}

// customizeLogAttribute applies custom formatting to log attributes
func customizeLogAttribute(a slog.Attr) slog.Attr {
	switch a.Key {
	case slog.TimeKey:
		a.Key = "ts" // Shorter timestamp key
	case slog.LevelKey:
		a.Key = "lvl" // Shorter level key
	case slog.MessageKey:
		a.Key = "msg" // Shorter message key
	}
	return a
}

// =============================================================================
// Context-Aware Logging
// =============================================================================

// GetLogger is an alias for LoggerWithContext for backward compatibility
func GetLogger(ctx context.Context) *slog.Logger {
	return LoggerWithContext(ctx)
}

// LoggerWithContext returns a logger enriched with context information
func LoggerWithContext(ctx context.Context) *slog.Logger {
	logger := slog.Default()

	// Enhance logger with OpenTelemetry trace information
	logger = enrichWithTraceInfo(ctx, logger)

	// Enhance logger with custom context fields
	logger = enrichWithCustomFields(ctx, logger)

	return logger
}

// enrichWithTraceInfo adds OpenTelemetry trace context to the logger
func enrichWithTraceInfo(ctx context.Context, logger *slog.Logger) *slog.Logger {
	span := trace.SpanFromContext(ctx)
	if !span.SpanContext().IsValid() {
		return logger
	}

	spanCtx := span.SpanContext()
	return logger.With(
		"trace_id", spanCtx.TraceID().String(),
		"span_id", spanCtx.SpanID().String(),
	)
}

// enrichWithCustomFields adds custom context fields to the logger
func enrichWithCustomFields(ctx context.Context, logger *slog.Logger) *slog.Logger {
	// Add trace ID if available
	if traceID := getTraceID(ctx); traceID != "" {
		logger = logger.With("custom_trace_id", traceID)
	}

	// Add tenant ID if available
	if tenantID := getTenantID(ctx); tenantID != "" {
		logger = logger.With("tenant_id", tenantID)
	}

	// Add event ID if available
	if eventID := getEventID(ctx); eventID != "" {
		logger = logger.With("event_id", eventID)
	}

	// Add attempt ID if available
	if attemptID := getAttemptID(ctx); attemptID != "" {
		logger = logger.With("attempt_id", attemptID)
	}

	return logger
}

// =============================================================================
// Context Field Extractors
// =============================================================================

// getTraceID extracts a custom trace ID from context
func getTraceID(ctx context.Context) string {
	if traceID, ok := ctx.Value("trace_id").(string); ok {
		return traceID
	}
	return ""
}

// getTenantID extracts tenant ID from context
func getTenantID(ctx context.Context) string {
	if tenantID, ok := ctx.Value("tenant_id").(string); ok {
		return tenantID
	}
	return ""
}

// getEventID extracts event ID from context
func getEventID(ctx context.Context) string {
	if eventID, ok := ctx.Value("event_id").(string); ok {
		return eventID
	}
	return ""
}

// getAttemptID extracts attempt ID from context
func getAttemptID(ctx context.Context) string {
	if attemptID, ok := ctx.Value("attempt_id").(string); ok {
		return attemptID
	}
	return ""
}

// =============================================================================
// Context Builder Functions
// =============================================================================

// WithTraceID adds a trace ID to the context
func WithTraceID(ctx context.Context, traceID string) context.Context {
	return context.WithValue(ctx, "trace_id", traceID)
}

// WithTenantID adds a tenant ID to the context
func WithTenantID(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, "tenant_id", tenantID)
}

// WithEventID adds an event ID to the context
func WithEventID(ctx context.Context, eventID string) context.Context {
	return context.WithValue(ctx, "event_id", eventID)
}

// WithAttemptID adds an attempt ID to the context
func WithAttemptID(ctx context.Context, attemptID string) context.Context {
	return context.WithValue(ctx, "attempt_id", attemptID)
}
