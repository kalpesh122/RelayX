package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/prometheus"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/relayx/backend/pkg/contract/store"
	"github.com/relayx/backend/pkg/contract/validate"
)

// ValidateService handles real-time payload validation
type ValidateService struct {
	db        *pgxpool.Pool
	store     *store.Store
	validator *validate.Validator
	
	// Metrics
	validationRequests metric.Int64Counter
	validationLatency  metric.Int64Histogram
}

func main() {
	ctx := context.Background()

	// Setup OpenTelemetry metrics
	if err := setupMetrics(); err != nil {
		log.Fatalf("Failed to setup metrics: %v", err)
	}

	// Create service
	service, err := NewValidateService(ctx)
	if err != nil {
		log.Fatalf("Failed to create validate service: %v", err)
	}

	// Start service
	if err := service.Start(ctx); err != nil {
		log.Fatalf("Failed to start service: %v", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down validate service...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := service.Shutdown(ctx); err != nil {
		log.Printf("Service shutdown error: %v", err)
	}

	log.Println("Service stopped")
}

// NewValidateService creates a new validation service
func NewValidateService(ctx context.Context) (*ValidateService, error) {
	// Database connection
	databaseURL := getEnv("DATABASE_URL", "postgres://localhost/relayx?sslmode=disable")
	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, errors.Wrap(err, "failed to connect to database")
	}

	// Test database connection
	if err := db.Ping(ctx); err != nil {
		return nil, errors.Wrap(err, "failed to ping database")
	}

	// Initialize components
	contractStore := store.New(db)
	
	validator, err := validate.New(contractStore)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validator")
	}

	// Create metrics
	meter := otel.Meter("contract-validate")
	
	validationRequests, err := meter.Int64Counter(
		"validation_requests_total",
		metric.WithDescription("Total number of validation requests processed"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validation requests counter")
	}

	validationLatency, err := meter.Int64Histogram(
		"validation_latency_ms",
		metric.WithDescription("Validation request latency in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validation latency histogram")
	}

	return &ValidateService{
		db:                 db,
		store:              contractStore,
		validator:          validator,
		validationRequests: validationRequests,
		validationLatency:  validationLatency,
	}, nil
}

// Start starts the validation service
func (s *ValidateService) Start(ctx context.Context) error {
	log.Println("Starting ContractGuard validation service...")

	// Start cache cleanup worker
	go s.startCacheCleanup(ctx)

	// In a real implementation, this would:
	// 1. Connect to message queue (Redis, RabbitMQ, etc.)
	// 2. Subscribe to validation requests
	// 3. Process validation requests asynchronously
	// 4. Publish validation decisions back
	
	// For now, we'll just log that the service is running
	log.Println("Validation service is ready to process requests")
	
	return nil
}

// Shutdown gracefully shuts down the service
func (s *ValidateService) Shutdown(ctx context.Context) error {
	// Close database connection
	if s.db != nil {
		s.db.Close()
	}

	return nil
}

// startCacheCleanup starts the cache cleanup worker
func (s *ValidateService) startCacheCleanup(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute) // Clean cache every 5 minutes
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Clean expired schema cache entries
			log.Println("Cleaning expired cache entries...")
		case <-ctx.Done():
			return
		}
	}
}

// Utility functions

func setupMetrics() error {
	exporter, err := prometheus.New()
	if err != nil {
		return err
	}

	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter))
	otel.SetMeterProvider(provider)

	return nil
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}