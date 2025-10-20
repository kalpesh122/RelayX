package observability

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	ServiceName    = "relayx"
	ServiceVersion = "1.0.0"
)

// TracingConfig contains configuration for distributed tracing
type TracingConfig struct {
	Enabled      bool    `env:"TRACING_ENABLED" envDefault:"true"`
	ExporterType string  `env:"TRACING_EXPORTER" envDefault:"stdout"` // stdout, otlp
	OTLPEndpoint string  `env:"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT" envDefault:"http://localhost:4318/v1/traces"`
	ServiceName  string  `env:"OTEL_SERVICE_NAME" envDefault:"relayx"`
	Environment  string  `env:"OTEL_ENVIRONMENT" envDefault:"development"`
	SampleRatio  float64 `env:"TRACING_SAMPLE_RATIO" envDefault:"1.0"`
}

var (
	tracer trace.Tracer
)

// InitTracing initializes OpenTelemetry tracing
func InitTracing(ctx context.Context, config TracingConfig) (*sdktrace.TracerProvider, error) {
	if !config.Enabled {
		// Set up a no-op tracer provider
		otel.SetTracerProvider(trace.NewNoopTracerProvider())
		tracer = otel.Tracer(config.ServiceName)
		return nil, nil
	}

	// Create resource with service information
	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(config.ServiceName),
			semconv.ServiceVersion(ServiceVersion),
			semconv.DeploymentEnvironment(config.Environment),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create resource: %w", err)
	}

	// Create exporter based on configuration
	var exporter sdktrace.SpanExporter
	switch config.ExporterType {
	case "otlp":
		exporter, err = otlptracehttp.New(ctx,
			otlptracehttp.WithEndpoint(config.OTLPEndpoint),
			otlptracehttp.WithInsecure(), // Use HTTPS in production
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create OTLP exporter: %w", err)
		}
	case "stdout":
		exporter, err = stdouttrace.New(
			stdouttrace.WithWriter(os.Stdout),
			stdouttrace.WithPrettyPrint(),
		)
		if err != nil {
			return nil, fmt.Errorf("failed to create stdout exporter: %w", err)
		}
	default:
		return nil, fmt.Errorf("unsupported exporter type: %s", config.ExporterType)
	}

	// Create tracer provider with batch processor
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sdktrace.TraceIDRatioBased(config.SampleRatio)),
	)

	// Set global tracer provider and propagator
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))

	// Create application tracer
	tracer = otel.Tracer(config.ServiceName)

	return tp, nil
}

// Tracer returns the global tracer instance
func Tracer() trace.Tracer {
	if tracer == nil {
		return otel.Tracer(ServiceName)
	}
	return tracer
}

// StartSpan creates and starts a new span with the given name
func StartSpan(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	return Tracer().Start(ctx, name, opts...)
}

// StartSpanWithAttributes creates a span with common attributes
func StartSpanWithAttributes(ctx context.Context, name string, attrs ...attribute.KeyValue) (context.Context, trace.Span) {
	return Tracer().Start(ctx, name, trace.WithAttributes(attrs...))
}

// AddSpanEvent adds an event to the current span
func AddSpanEvent(ctx context.Context, name string, attrs ...attribute.KeyValue) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.AddEvent(name, trace.WithAttributes(attrs...))
	}
}

// SetSpanAttributes sets attributes on the current span
func SetSpanAttributes(ctx context.Context, attrs ...attribute.KeyValue) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.SetAttributes(attrs...)
	}
}

// SetSpanError records an error on the current span
func SetSpanError(ctx context.Context, err error) {
	span := trace.SpanFromContext(ctx)
	if span.IsRecording() {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}

// Common attribute keys for consistency across the application
var (
	// Service attributes
	AttrServiceComponent = attribute.Key("service.component")
	AttrServiceOperation = attribute.Key("service.operation")

	// Tenant attributes
	AttrTenantID = attribute.Key("tenant.id")

	// Event attributes
	AttrEventID    = attribute.Key("event.id")
	AttrEventType  = attribute.Key("event.type")
	AttrEventTopic = attribute.Key("event.topic")
	AttrEventSize  = attribute.Key("event.size_bytes")

	// Subscription attributes
	AttrSubscriptionID   = attribute.Key("subscription.id")
	AttrSubscriptionType = attribute.Key("subscription.type")

	// Endpoint attributes
	AttrEndpointID  = attribute.Key("endpoint.id")
	AttrEndpointURL = attribute.Key("endpoint.url")

	// Delivery attributes
	AttrDeliveryAttempt = attribute.Key("delivery.attempt")
	AttrDeliveryStatus  = attribute.Key("delivery.status")
	AttrDeliveryLatency = attribute.Key("delivery.latency_ms")

	// WebSocket attributes
	AttrWSConnectionID = attribute.Key("websocket.connection_id")
	AttrWSEventCount   = attribute.Key("websocket.event_count")

	// Database attributes
	AttrDBQuery     = attribute.Key("db.query")
	AttrDBTable     = attribute.Key("db.table")
	AttrDBOperation = attribute.Key("db.operation")
	AttrDBDuration  = attribute.Key("db.duration_ms")

	// Redis attributes
	AttrRedisCommand  = attribute.Key("redis.command")
	AttrRedisKey      = attribute.Key("redis.key")
	AttrRedisDuration = attribute.Key("redis.duration_ms")

	// HTTP attributes
	AttrHTTPStatusCode = attribute.Key("http.status_code")
	AttrHTTPMethod     = attribute.Key("http.method")
	AttrHTTPURL        = attribute.Key("http.url")
	AttrHTTPUserAgent  = attribute.Key("http.user_agent")
)

// Component names for consistent span naming
const (
	ComponentIngest     = "ingest"
	ComponentScheduler  = "scheduler"
	ComponentDelivery   = "delivery"
	ComponentWebSocket  = "websocket"
	ComponentManagement = "management"
	ComponentAuth       = "auth"
	ComponentDatabase   = "database"
	ComponentRedis      = "redis"
)

// Helper functions for common tracing patterns

// TraceDBOperation creates a span for database operations
func TraceDBOperation(ctx context.Context, operation, table, query string) (context.Context, trace.Span) {
	return StartSpanWithAttributes(ctx, fmt.Sprintf("db.%s", operation),
		AttrServiceComponent.String(ComponentDatabase),
		AttrDBOperation.String(operation),
		AttrDBTable.String(table),
		AttrDBQuery.String(query),
	)
}

// TraceRedisOperation creates a span for Redis operations
func TraceRedisOperation(ctx context.Context, command, key string) (context.Context, trace.Span) {
	return StartSpanWithAttributes(ctx, fmt.Sprintf("redis.%s", command),
		AttrServiceComponent.String(ComponentRedis),
		AttrRedisCommand.String(command),
		AttrRedisKey.String(key),
	)
}

// TraceEventOperation creates a span for event processing operations
func TraceEventOperation(ctx context.Context, operation, eventID, eventType string) (context.Context, trace.Span) {
	return StartSpanWithAttributes(ctx, operation,
		AttrServiceOperation.String(operation),
		AttrEventID.String(eventID),
		AttrEventType.String(eventType),
	)
}

// TraceDeliveryOperation creates a span for delivery operations
func TraceDeliveryOperation(ctx context.Context, operation string, attempt int, endpointID string) (context.Context, trace.Span) {
	return StartSpanWithAttributes(ctx, operation,
		AttrServiceComponent.String(ComponentDelivery),
		AttrServiceOperation.String(operation),
		AttrDeliveryAttempt.Int(attempt),
		AttrEndpointID.String(endpointID),
	)
}

// TraceWebSocketOperation creates a span for WebSocket operations
func TraceWebSocketOperation(ctx context.Context, operation, connectionID string) (context.Context, trace.Span) {
	return StartSpanWithAttributes(ctx, operation,
		AttrServiceComponent.String(ComponentWebSocket),
		AttrServiceOperation.String(operation),
		AttrWSConnectionID.String(connectionID),
	)
}
