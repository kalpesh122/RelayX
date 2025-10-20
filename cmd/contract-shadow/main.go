package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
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
	"github.com/relayx/backend/pkg/contract/types"
)

// ShadowService handles shadow endpoint deliveries
type ShadowService struct {
	db     *pgxpool.Pool
	store  *store.Store
	client *http.Client
	
	// Metrics
	shadowDeliveries     metric.Int64Counter
	deliveryDuration     metric.Int64Histogram
	deliveryErrors       metric.Int64Counter
	queueSize           metric.Int64Gauge
}

func main() {
	ctx := context.Background()

	// Setup OpenTelemetry metrics
	if err := setupMetrics(); err != nil {
		log.Fatalf("Failed to setup metrics: %v", err)
	}

	// Create service
	service, err := NewShadowService(ctx)
	if err != nil {
		log.Fatalf("Failed to create shadow service: %v", err)
	}

	// Start service
	if err := service.Start(ctx); err != nil {
		log.Fatalf("Failed to start service: %v", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down shadow service...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := service.Shutdown(ctx); err != nil {
		log.Printf("Service shutdown error: %v", err)
	}

	log.Println("Service stopped")
}

// NewShadowService creates a new shadow delivery service
func NewShadowService(ctx context.Context) (*ShadowService, error) {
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

	// Create HTTP client with timeouts
	client := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	// Create metrics
	meter := otel.Meter("contract-shadow")
	
	shadowDeliveries, err := meter.Int64Counter(
		"shadow_deliveries_total",
		metric.WithDescription("Total number of shadow deliveries attempted"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create shadow deliveries counter")
	}

	deliveryDuration, err := meter.Int64Histogram(
		"shadow_delivery_duration_ms",
		metric.WithDescription("Shadow delivery duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create delivery duration histogram")
	}

	deliveryErrors, err := meter.Int64Counter(
		"shadow_delivery_errors_total",
		metric.WithDescription("Total number of shadow delivery errors"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create delivery errors counter")
	}

	queueSize, err := meter.Int64Gauge(
		"shadow_queue_size",
		metric.WithDescription("Current size of shadow delivery queue"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create queue size gauge")
	}

	return &ShadowService{
		db:               db,
		store:            contractStore,
		client:           client,
		shadowDeliveries: shadowDeliveries,
		deliveryDuration: deliveryDuration,
		deliveryErrors:   deliveryErrors,
		queueSize:        queueSize,
	}, nil
}

// Start starts the shadow delivery service
func (s *ShadowService) Start(ctx context.Context) error {
	log.Println("Starting ContractGuard shadow delivery service...")

	// Start delivery workers
	workerCount := getEnvInt("SHADOW_WORKERS", 5)
	for i := 0; i < workerCount; i++ {
		go s.startDeliveryWorker(ctx, i)
	}

	// Start queue size monitor
	go s.startQueueMonitor(ctx)

	// Start cleanup worker
	go s.startCleanupWorker(ctx)

	log.Printf("Shadow service started with %d workers", workerCount)
	return nil
}

// Shutdown gracefully shuts down the service
func (s *ShadowService) Shutdown(ctx context.Context) error {
	// Close HTTP client
	s.client.CloseIdleConnections()

	// Close database connection
	if s.db != nil {
		s.db.Close()
	}

	return nil
}

// startDeliveryWorker starts a worker to process shadow deliveries
func (s *ShadowService) startDeliveryWorker(ctx context.Context, workerID int) {
	ticker := time.NewTicker(1 * time.Second) // Check for work every second
	defer ticker.Stop()

	log.Printf("Starting shadow delivery worker %d", workerID)

	for {
		select {
		case <-ticker.C:
			if err := s.processDeliveries(ctx, workerID); err != nil {
				log.Printf("Worker %d error: %v", workerID, err)
			}
		case <-ctx.Done():
			log.Printf("Stopping shadow delivery worker %d", workerID)
			return
		}
	}
}

// processDeliveries processes pending shadow deliveries
func (s *ShadowService) processDeliveries(ctx context.Context, workerID int) error {
	// Get batch of pending deliveries
	batchSize := 10
	items, err := s.store.DequeueShadowDeliveries(ctx, batchSize)
	if err != nil {
		return errors.Wrap(err, "failed to dequeue shadow deliveries")
	}

	if len(items) == 0 {
		return nil // No work to do
	}

	log.Printf("Worker %d processing %d shadow deliveries", workerID, len(items))

	// Process each delivery
	for _, item := range items {
		if err := s.deliverToShadow(ctx, item); err != nil {
			log.Printf("Worker %d failed to deliver item %d: %v", workerID, item.ID, err)
			
			// Mark as failed
			if err := s.store.UpdateShadowDeliveryStatus(ctx, item.ID, types.ShadowFailed); err != nil {
				log.Printf("Failed to mark delivery %d as failed: %v", item.ID, err)
			}
			continue
		}

		// Mark as completed
		if err := s.store.UpdateShadowDeliveryStatus(ctx, item.ID, types.ShadowCompleted); err != nil {
			log.Printf("Failed to mark delivery %d as completed: %v", item.ID, err)
		}
	}

	return nil
}

// deliverToShadow delivers a payload to a shadow endpoint
func (s *ShadowService) deliverToShadow(ctx context.Context, item *types.ShadowQueueItem) error {
	start := time.Now()

	// Parse headers
	var headers map[string]string
	if err := json.Unmarshal(item.Headers, &headers); err != nil {
		return errors.Wrap(err, "failed to parse headers")
	}

	// Create HTTP request
	req, err := http.NewRequestWithContext(ctx, "POST", item.EndpointURL, bytes.NewReader(item.Payload))
	if err != nil {
		return errors.Wrap(err, "failed to create request")
	}

	// Set headers
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "RelayX-ContractGuard-Shadow/1.0")
	req.Header.Set("X-Shadow-Delivery", "true")
	req.Header.Set("X-Schema-Version", fmt.Sprintf("%d", item.SchemaVersion))
	
	for key, value := range headers {
		// Skip certain headers that shouldn't be forwarded
		if key == "Authorization" || key == "X-API-Key" {
			continue
		}
		req.Header.Set(key, value)
	}

	// Make request
	resp, err := s.client.Do(req)
	if err != nil {
		s.deliveryErrors.Add(ctx, 1)
		return errors.Wrap(err, "HTTP request failed")
	}
	defer resp.Body.Close()

	// Read response (for logging purposes)
	respBody, _ := io.ReadAll(resp.Body)
	
	// Record metrics
	duration := time.Since(start)
	s.deliveryDuration.Record(ctx, duration.Milliseconds())
	s.shadowDeliveries.Add(ctx, 1)

	// Check response status
	if resp.StatusCode >= 400 {
		s.deliveryErrors.Add(ctx, 1)
		return fmt.Errorf("shadow endpoint returned status %d: %s", resp.StatusCode, string(respBody))
	}

	log.Printf("Shadow delivery to %s completed in %v (status: %d)", 
		item.EndpointURL, duration, resp.StatusCode)

	return nil
}

// startQueueMonitor monitors the shadow delivery queue size
func (s *ShadowService) startQueueMonitor(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second) // Monitor every 30 seconds
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// This would need a method to count pending items in the store
			// For now, we'll just record a placeholder
			s.queueSize.Record(ctx, 0)
		case <-ctx.Done():
			return
		}
	}
}

// startCleanupWorker starts the cleanup worker for old deliveries
func (s *ShadowService) startCleanupWorker(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour) // Cleanup every hour
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Clean up deliveries older than 7 days
			retentionPeriod := 7 * 24 * time.Hour
			if err := s.store.CleanupShadowQueue(ctx, retentionPeriod); err != nil {
				log.Printf("Shadow queue cleanup error: %v", err)
			} else {
				log.Println("Shadow queue cleanup completed")
			}
		case <-ctx.Done():
			return
		}
	}
}

// EnqueueShadowDelivery adds a shadow delivery to the queue (called by validation service)
func (s *ShadowService) EnqueueShadowDelivery(ctx context.Context, subscriptionID, endpointURL string, headers map[string]string, payload json.RawMessage, schemaVersion int) error {
	headersJSON, err := json.Marshal(headers)
	if err != nil {
		return errors.Wrap(err, "failed to marshal headers")
	}

	item := &types.ShadowQueueItem{
		SubscriptionID: subscriptionID,
		EndpointURL:    endpointURL,
		Headers:        headersJSON,
		Payload:        payload,
		SchemaVersion:  schemaVersion,
	}

	return s.store.EnqueueShadowDelivery(ctx, item)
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

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}