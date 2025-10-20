package observability

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	prometheusexporter "go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	semconv "go.opentelemetry.io/otel/semconv/v1.17.0"
)

// MetricsConfig contains configuration for metrics collection
type MetricsConfig struct {
	Enabled bool   `env:"METRICS_ENABLED" envDefault:"true"`
	Port    string `env:"METRICS_PORT" envDefault:"9090"`
	Path    string `env:"METRICS_PATH" envDefault:"/metrics"`
}

// Metrics holds all application metrics
type Metrics struct {
	// Event metrics
	EventsIngested  metric.Int64Counter
	EventsPublished metric.Int64Counter
	EventSize       metric.Int64Histogram

	// Delivery metrics
	DeliveryAttempts metric.Int64Counter
	DeliveryDuration metric.Float64Histogram
	DeliveryErrors   metric.Int64Counter

	// WebSocket metrics
	WebSocketConnections metric.Int64Gauge
	WebSocketMessages    metric.Int64Counter
	WebSocketErrors      metric.Int64Counter

	// Database metrics
	DatabaseQueries       metric.Int64Counter
	DatabaseQueryDuration metric.Float64Histogram
	DatabaseConnections   metric.Int64Gauge

	// Redis metrics
	RedisCommands        metric.Int64Counter
	RedisCommandDuration metric.Float64Histogram

	// HTTP metrics
	HTTPRequests        metric.Int64Counter
	HTTPRequestDuration metric.Float64Histogram
	HTTPErrors          metric.Int64Counter

	// Circuit breaker metrics
	CircuitBreakerState metric.Int64Gauge
	CircuitBreakerTrips metric.Int64Counter

	// Rate limiting metrics
	RateLimitHits   metric.Int64Counter
	RateLimitPasses metric.Int64Counter

	// Worker metrics
	WorkerTasksProcessed metric.Int64Counter
	WorkerTaskDuration   metric.Float64Histogram
	WorkerQueueSize      metric.Int64Gauge

	// Business metrics
	ActiveSubscriptions metric.Int64Gauge
	ActiveEndpoints     metric.Int64Gauge
	TenantCount         metric.Int64Gauge
}

var globalMetrics *Metrics

// mustResource creates a resource or panics
func mustResource() *resource.Resource {
	res, err := resource.New(context.Background(),
		resource.WithAttributes(
			semconv.ServiceName(ServiceName),
			semconv.ServiceVersion(ServiceVersion),
		),
	)
	if err != nil {
		panic(fmt.Errorf("failed to create resource: %w", err))
	}
	return res
}

// InitMetrics initializes the metrics system
func InitMetrics(ctx context.Context, config MetricsConfig) (*Metrics, error) {
	if !config.Enabled {
		return &Metrics{}, nil
	}

	// Create Prometheus exporter
	exporter, err := prometheusexporter.New()
	if err != nil {
		return nil, fmt.Errorf("failed to create prometheus exporter: %w", err)
	}

	// Create meter provider
	provider := sdkmetric.NewMeterProvider(
		sdkmetric.WithReader(exporter),
		sdkmetric.WithResource(mustResource()),
	)

	// Set global meter provider
	otel.SetMeterProvider(provider)

	// Create meter
	meter := otel.Meter("github.com/relayx/observability")

	// Initialize all metrics
	metrics := &Metrics{}

	// Event metrics
	if metrics.EventsIngested, err = meter.Int64Counter(
		"events_ingested_total",
		metric.WithDescription("Total number of events ingested"),
	); err != nil {
		return nil, fmt.Errorf("failed to create events_ingested metric: %w", err)
	}

	if metrics.EventsPublished, err = meter.Int64Counter(
		"events_published_total",
		metric.WithDescription("Total number of events published"),
	); err != nil {
		return nil, fmt.Errorf("failed to create events_published metric: %w", err)
	}

	if metrics.EventSize, err = meter.Int64Histogram(
		"event_size_bytes",
		metric.WithDescription("Size of events in bytes"),
		metric.WithExplicitBucketBoundaries(100, 1000, 10000, 100000, 1000000),
	); err != nil {
		return nil, fmt.Errorf("failed to create event_size metric: %w", err)
	}

	// Delivery metrics
	if metrics.DeliveryAttempts, err = meter.Int64Counter(
		"delivery_attempts_total",
		metric.WithDescription("Total number of delivery attempts"),
	); err != nil {
		return nil, fmt.Errorf("failed to create delivery_attempts metric: %w", err)
	}

	if metrics.DeliveryDuration, err = meter.Float64Histogram(
		"delivery_duration_seconds",
		metric.WithDescription("Duration of delivery attempts in seconds"),
		metric.WithExplicitBucketBoundaries(0.001, 0.01, 0.1, 0.5, 1, 2, 5, 10, 30),
	); err != nil {
		return nil, fmt.Errorf("failed to create delivery_duration metric: %w", err)
	}

	if metrics.DeliveryErrors, err = meter.Int64Counter(
		"delivery_errors_total",
		metric.WithDescription("Total number of delivery errors"),
	); err != nil {
		return nil, fmt.Errorf("failed to create delivery_errors metric: %w", err)
	}

	// WebSocket metrics
	if metrics.WebSocketConnections, err = meter.Int64Gauge(
		"websocket_connections",
		metric.WithDescription("Number of active WebSocket connections"),
	); err != nil {
		return nil, fmt.Errorf("failed to create websocket_connections metric: %w", err)
	}

	if metrics.WebSocketMessages, err = meter.Int64Counter(
		"websocket_messages_total",
		metric.WithDescription("Total number of WebSocket messages sent"),
	); err != nil {
		return nil, fmt.Errorf("failed to create websocket_messages metric: %w", err)
	}

	// Database metrics
	if metrics.DatabaseQueries, err = meter.Int64Counter(
		"database_queries_total",
		metric.WithDescription("Total number of database queries"),
	); err != nil {
		return nil, fmt.Errorf("failed to create database_queries metric: %w", err)
	}

	if metrics.DatabaseQueryDuration, err = meter.Float64Histogram(
		"database_query_duration_seconds",
		metric.WithDescription("Duration of database queries in seconds"),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.05, 0.1, 0.5, 1, 5),
	); err != nil {
		return nil, fmt.Errorf("failed to create database_query_duration metric: %w", err)
	}

	// Redis metrics
	if metrics.RedisCommands, err = meter.Int64Counter(
		"redis_commands_total",
		metric.WithDescription("Total number of Redis commands"),
	); err != nil {
		return nil, fmt.Errorf("failed to create redis_commands metric: %w", err)
	}

	// HTTP metrics
	if metrics.HTTPRequests, err = meter.Int64Counter(
		"http_requests_total",
		metric.WithDescription("Total number of HTTP requests"),
	); err != nil {
		return nil, fmt.Errorf("failed to create http_requests metric: %w", err)
	}

	if metrics.HTTPRequestDuration, err = meter.Float64Histogram(
		"http_request_duration_seconds",
		metric.WithDescription("Duration of HTTP requests in seconds"),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	); err != nil {
		return nil, fmt.Errorf("failed to create http_request_duration metric: %w", err)
	}

	// Worker metrics
	if metrics.WorkerTasksProcessed, err = meter.Int64Counter(
		"worker_tasks_processed_total",
		metric.WithDescription("Total number of worker tasks processed"),
	); err != nil {
		return nil, fmt.Errorf("failed to create worker_tasks_processed metric: %w", err)
	}

	if metrics.WorkerTaskDuration, err = meter.Float64Histogram(
		"worker_task_duration_seconds",
		metric.WithDescription("Duration of worker task processing in seconds"),
		metric.WithExplicitBucketBoundaries(0.01, 0.1, 0.5, 1, 5, 10, 30, 60),
	); err != nil {
		return nil, fmt.Errorf("failed to create worker_task_duration metric: %w", err)
	}

	// Set global metrics
	globalMetrics = metrics

	return metrics, nil
}

// GetMetrics returns the global metrics instance
func GetMetrics() *Metrics {
	if globalMetrics == nil {
		return &Metrics{} // Return empty metrics if not initialized
	}
	return globalMetrics
}

// StartMetricsServer starts the Prometheus metrics HTTP server
func StartMetricsServer(config MetricsConfig) error {
	if !config.Enabled {
		return nil
	}

	mux := http.NewServeMux()
	mux.Handle(config.Path, promhttp.Handler())

	server := &http.Server{
		Addr:    ":" + config.Port,
		Handler: mux,
	}

	return server.ListenAndServe()
}

// Helper functions for recording metrics

// RecordEventIngested records an event ingestion
func RecordEventIngested(ctx context.Context, tenantID, eventType string, size int64) {
	if metrics := GetMetrics(); metrics.EventsIngested != nil {
		metrics.EventsIngested.Add(ctx, 1, metric.WithAttributes(
			attribute.String("tenant_id", tenantID),
			attribute.String("event_type", eventType),
		))

		if metrics.EventSize != nil {
			metrics.EventSize.Record(ctx, size, metric.WithAttributes(
				attribute.String("tenant_id", tenantID),
				attribute.String("event_type", eventType),
			))
		}
	}
}

// RecordDeliveryAttempt records a delivery attempt
func RecordDeliveryAttempt(ctx context.Context, tenantID, endpointID, status string, duration time.Duration) {
	if metrics := GetMetrics(); metrics.DeliveryAttempts != nil {
		metrics.DeliveryAttempts.Add(ctx, 1, metric.WithAttributes(
			attribute.String("tenant_id", tenantID),
			attribute.String("endpoint_id", endpointID),
			attribute.String("status", status),
		))

		if metrics.DeliveryDuration != nil {
			metrics.DeliveryDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
				attribute.String("tenant_id", tenantID),
				attribute.String("endpoint_id", endpointID),
				attribute.String("status", status),
			))
		}

		if status == "error" && metrics.DeliveryErrors != nil {
			metrics.DeliveryErrors.Add(ctx, 1, metric.WithAttributes(
				attribute.String("tenant_id", tenantID),
				attribute.String("endpoint_id", endpointID),
			))
		}
	}
}

// RecordHTTPRequest records an HTTP request
func RecordHTTPRequest(ctx context.Context, method, path string, statusCode int, duration time.Duration) {
	if metrics := GetMetrics(); metrics.HTTPRequests != nil {
		metrics.HTTPRequests.Add(ctx, 1, metric.WithAttributes(
			attribute.String("method", method),
			attribute.String("path", path),
			attribute.Int("status_code", statusCode),
		))

		if metrics.HTTPRequestDuration != nil {
			metrics.HTTPRequestDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
				attribute.String("method", method),
				attribute.String("path", path),
				attribute.Int("status_code", statusCode),
			))
		}
	}
}

// RecordDatabaseQuery records a database query
func RecordDatabaseQuery(ctx context.Context, operation, table string, duration time.Duration, success bool) {
	if metrics := GetMetrics(); metrics.DatabaseQueries != nil {
		status := "success"
		if !success {
			status = "error"
		}

		metrics.DatabaseQueries.Add(ctx, 1, metric.WithAttributes(
			attribute.String("operation", operation),
			attribute.String("table", table),
			attribute.String("status", status),
		))

		if metrics.DatabaseQueryDuration != nil {
			metrics.DatabaseQueryDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
				attribute.String("operation", operation),
				attribute.String("table", table),
				attribute.String("status", status),
			))
		}
	}
}

// RecordRedisCommand records a Redis command
func RecordRedisCommand(ctx context.Context, command string, duration time.Duration, success bool) {
	if metrics := GetMetrics(); metrics.RedisCommands != nil {
		status := "success"
		if !success {
			status = "error"
		}

		metrics.RedisCommands.Add(ctx, 1, metric.WithAttributes(
			attribute.String("command", command),
			attribute.String("status", status),
		))

		if metrics.RedisCommandDuration != nil {
			metrics.RedisCommandDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
				attribute.String("command", command),
				attribute.String("status", status),
			))
		}
	}
}

// SetWebSocketConnections sets the current number of WebSocket connections
func SetWebSocketConnections(ctx context.Context, count int64) {
	if metrics := GetMetrics(); metrics.WebSocketConnections != nil {
		metrics.WebSocketConnections.Record(ctx, count)
	}
}

// RecordWorkerTask records a worker task processing
func RecordWorkerTask(ctx context.Context, taskType string, duration time.Duration, success bool) {
	if metrics := GetMetrics(); metrics.WorkerTasksProcessed != nil {
		status := "success"
		if !success {
			status = "error"
		}

		metrics.WorkerTasksProcessed.Add(ctx, 1, metric.WithAttributes(
			attribute.String("task_type", taskType),
			attribute.String("status", status),
		))

		if metrics.WorkerTaskDuration != nil {
			metrics.WorkerTaskDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(
				attribute.String("task_type", taskType),
				attribute.String("status", status),
			))
		}
	}
}
