package main

import (
	"context"
	"fmt"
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

	"github.com/relayx/backend/pkg/trace/erasure"
	"github.com/relayx/backend/pkg/trace/store"
	"github.com/relayx/backend/pkg/trace/vendors"
)

// Worker handles erasure task processing
type Worker struct {
	db           *pgxpool.Pool
	store        *store.Store
	registry     *vendors.Registry
	orchestrator *erasure.Orchestrator
	connectors   *erasure.ConnectorFactory
	
	// Configuration
	maxConcurrency int
	
	// Metrics
	tasksProcessed  metric.Int64Counter
	taskDuration    metric.Int64Histogram
	activeWorkers   metric.Int64Gauge
	queueSize       metric.Int64Gauge
}

func main() {
	ctx := context.Background()

	// Setup OpenTelemetry metrics
	if err := setupMetrics(); err != nil {
		log.Fatalf("Failed to setup metrics: %v", err)
	}

	// Create worker
	worker, err := NewWorker(ctx)
	if err != nil {
		log.Fatalf("Failed to create worker: %v", err)
	}

	// Start worker
	if err := worker.Start(ctx); err != nil {
		log.Fatalf("Failed to start worker: %v", err)
	}

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down TraceGraph worker...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := worker.Shutdown(ctx); err != nil {
		log.Printf("Worker shutdown error: %v", err)
	}

	log.Println("Worker stopped")
}

// NewWorker creates a new erasure task worker
func NewWorker(ctx context.Context) (*Worker, error) {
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
	traceStore, err := store.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create store")
	}

	registry, err := vendors.New(db)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create vendor registry")
	}

	orchestrator, err := erasure.New(db, traceStore)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create erasure orchestrator")
	}

	connectors := erasure.NewConnectorFactory(registry)

	// Create metrics
	meter := otel.Meter("trace-worker")
	
	tasksProcessed, err := meter.Int64Counter(
		"erasure_tasks_processed_total",
		metric.WithDescription("Total number of erasure tasks processed"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create tasks processed counter")
	}

	taskDuration, err := meter.Int64Histogram(
		"erasure_task_duration_ms",
		metric.WithDescription("Erasure task duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create task duration histogram")
	}

	activeWorkers, err := meter.Int64Gauge(
		"erasure_active_workers",
		metric.WithDescription("Current number of active worker goroutines"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create active workers gauge")
	}

	queueSize, err := meter.Int64Gauge(
		"erasure_queue_size",
		metric.WithDescription("Current size of erasure task queue"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create queue size gauge")
	}

	maxConcurrency := getEnvInt("ERASURE_MAX_CONCURRENCY", 10)

	return &Worker{
		db:             db,
		store:          traceStore,
		registry:       registry,
		orchestrator:   orchestrator,
		connectors:     connectors,
		maxConcurrency: maxConcurrency,
		tasksProcessed: tasksProcessed,
		taskDuration:   taskDuration,
		activeWorkers:  activeWorkers,
		queueSize:      queueSize,
	}, nil
}

// Start starts the worker
func (w *Worker) Start(ctx context.Context) error {
	log.Printf("Starting TraceGraph erasure worker with %d max concurrency", w.maxConcurrency)

	// Start worker goroutines
	for i := 0; i < w.maxConcurrency; i++ {
		go w.workerLoop(ctx, i)
	}

	// Start monitoring goroutines
	go w.metricsLoop(ctx)
	go w.healthLoop(ctx)

	return nil
}

// Shutdown gracefully shuts down the worker
func (w *Worker) Shutdown(ctx context.Context) error {
	// Close database connection
	if w.db != nil {
		w.db.Close()
	}

	return nil
}

// workerLoop is the main processing loop for a worker goroutine
func (w *Worker) workerLoop(ctx context.Context, workerID int) {
	log.Printf("Starting worker %d", workerID)

	for {
		select {
		case <-ctx.Done():
			log.Printf("Worker %d stopping", workerID)
			return
		default:
			// Process next task
			if err := w.processNextTask(ctx, workerID); err != nil {
				log.Printf("Worker %d error: %v", workerID, err)
				time.Sleep(1 * time.Second) // Brief pause on error
			}
		}
	}
}

// processNextTask gets and processes the next pending erasure task
func (w *Worker) processNextTask(ctx context.Context, workerID int) error {
	// Get next pending task
	task, err := w.orchestrator.GetNextPendingTask(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to get next task")
	}

	if task == nil {
		// No tasks available - wait a bit
		time.Sleep(2 * time.Second)
		return nil
	}

	start := time.Now()
	log.Printf("Worker %d processing task %d for vendor %s", workerID, task.ID, task.VendorID)

	// Track active worker
	w.activeWorkers.Add(ctx, 1)
	defer w.activeWorkers.Add(ctx, -1)

	// Get connector for vendor
	connector, err := w.connectors.GetConnector(ctx, task.VendorID)
	if err != nil {
		w.updateTaskError(ctx, task.ID, fmt.Sprintf("connector creation failed: %v", err))
		return errors.Wrapf(err, "failed to get connector for vendor %s", task.VendorID)
	}

	// Add retry wrapper
	retryConnector := erasure.NewRetryableConnector(
		connector,
		getEnvInt("ERASURE_MAX_RETRIES", 3),
		[]time.Duration{
			time.Duration(getEnvInt("ERASURE_BACKOFF_1", 200)) * time.Millisecond,
			time.Duration(getEnvInt("ERASURE_BACKOFF_2", 2000)) * time.Millisecond,
			time.Duration(getEnvInt("ERASURE_BACKOFF_3", 5000)) * time.Millisecond,
		},
	)

	// Get campaign details for identity token
	campaign, err := w.orchestrator.GetCampaign(ctx, task.CampaignID)
	if err != nil {
		w.updateTaskError(ctx, task.ID, fmt.Sprintf("campaign retrieval failed: %v", err))
		return errors.Wrapf(err, "failed to get campaign %s", task.CampaignID)
	}

	// Execute erasure
	result := retryConnector.Delete(ctx, task.CampaignID, task.VendorID, campaign.IdentityTok)

	// Update task with result
	var errorMessage *string
	if result.Error != "" {
		errorMessage = &result.Error
	}

	err = w.orchestrator.UpdateTaskStatus(ctx, task.ID, result.Status, result.ReceiptRef, errorMessage)
	if err != nil {
		return errors.Wrap(err, "failed to update task status")
	}

	// Record metrics
	duration := time.Since(start)
	w.taskDuration.Record(ctx, duration.Milliseconds())
	w.tasksProcessed.Add(ctx, 1)

	log.Printf("Worker %d completed task %d in %v (status: %s)", 
		workerID, task.ID, duration, result.Status)

	return nil
}

// updateTaskError is a helper to update task with error status
func (w *Worker) updateTaskError(ctx context.Context, taskID int64, errorMsg string) {
	if err := w.orchestrator.UpdateTaskStatus(ctx, taskID, "exception", nil, &errorMsg); err != nil {
		log.Printf("Failed to update task %d with error: %v", taskID, err)
	}
}

// metricsLoop periodically updates metrics
func (w *Worker) metricsLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Update campaign count
			if count, err := w.orchestrator.GetActiveCampaignCount(ctx); err == nil {
				w.queueSize.Record(ctx, count)
			}

		case <-ctx.Done():
			return
		}
	}
}

// healthLoop performs periodic health checks and maintenance
func (w *Worker) healthLoop(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			// Refresh vendor registry cache
			if err := w.registry.RefreshCache(ctx); err != nil {
				log.Printf("Failed to refresh vendor cache: %v", err)
			}

			// Cleanup old partitions (if configured)
			retentionDays := getEnvInt("LINEAGE_RETENTION_DAYS", 365)
			if retentionDays > 0 {
				if err := w.store.CleanupOldPartitions(ctx, retentionDays); err != nil {
					log.Printf("Failed to cleanup old partitions: %v", err)
				}
			}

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

func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}