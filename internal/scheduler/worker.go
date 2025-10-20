package scheduler

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/relayx/internal/observability"
)

// Worker represents a delivery worker that processes tasks
type Worker struct {
	id        string
	scheduler *Service
	config    *WorkerConfig
	processor TaskProcessor

	// Concurrency control
	semaphore chan struct{}
	wg        sync.WaitGroup

	// Lifecycle
	running  bool
	mu       sync.RWMutex
	cancelFn context.CancelFunc
}

// WorkerConfig contains worker-specific configuration
type WorkerConfig struct {
	MaxConcurrency int           `json:"max_concurrency"`
	BatchSize      int           `json:"batch_size"`
	PollInterval   time.Duration `json:"poll_interval"`
	ProcessTimeout time.Duration `json:"process_timeout"`
	IdleBackoff    time.Duration `json:"idle_backoff"`
	MaxIdleBackoff time.Duration `json:"max_idle_backoff"`
}

// DefaultWorkerConfig returns default worker configuration
func DefaultWorkerConfig() *WorkerConfig {
	return &WorkerConfig{
		MaxConcurrency: 10,
		BatchSize:      50,
		PollInterval:   1 * time.Second,
		ProcessTimeout: 30 * time.Second,
		IdleBackoff:    1 * time.Second,
		MaxIdleBackoff: 10 * time.Second,
	}
}

// TaskProcessor defines the interface for processing delivery tasks
type TaskProcessor interface {
	ProcessTask(ctx context.Context, task *DeliveryTask) error
}

// NewWorker creates a new delivery worker
func NewWorker(id string, scheduler *Service, processor TaskProcessor, config *WorkerConfig) *Worker {
	if config == nil {
		config = DefaultWorkerConfig()
	}

	return &Worker{
		id:        id,
		scheduler: scheduler,
		config:    config,
		processor: processor,
		semaphore: make(chan struct{}, config.MaxConcurrency),
	}
}

// Start begins processing tasks
func (w *Worker) Start(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if w.running {
		return fmt.Errorf("worker %s is already running", w.id)
	}

	// Create cancellable context
	workerCtx, cancel := context.WithCancel(ctx)
	w.cancelFn = cancel
	w.running = true

	logger := observability.GetLogger(ctx)
	logger.Info("Starting delivery worker", "worker_id", w.id)

	// Start worker loop
	go w.workerLoop(workerCtx)

	return nil
}

// Stop gracefully stops the worker
func (w *Worker) Stop(ctx context.Context) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if !w.running {
		return nil
	}

	logger := observability.GetLogger(ctx)
	logger.Info("Stopping delivery worker", "worker_id", w.id)

	// Cancel worker context
	if w.cancelFn != nil {
		w.cancelFn()
	}

	// Wait for all tasks to complete with timeout
	done := make(chan struct{})
	go func() {
		w.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Info("Worker stopped gracefully", "worker_id", w.id)
	case <-ctx.Done():
		logger.Warn("Worker stop timeout reached", "worker_id", w.id)
	}

	w.running = false
	return nil
}

// IsRunning returns whether the worker is currently running
func (w *Worker) IsRunning() bool {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.running
}

// workerLoop is the main worker processing loop
func (w *Worker) workerLoop(ctx context.Context) {
	logger := observability.GetLogger(ctx)
	backoff := w.config.IdleBackoff

	for {
		select {
		case <-ctx.Done():
			logger.Info("Worker loop stopping", "worker_id", w.id)
			return
		default:
			// Lease tasks from scheduler
			lease, err := w.scheduler.LeaseTasks(ctx, w.config.BatchSize)
			if err != nil {
				logger.Error("Failed to lease tasks", "error", err, "worker_id", w.id)
				w.backoffSleep(ctx, backoff)
				continue
			}

			if lease == nil || len(lease.Tasks) == 0 {
				// No tasks available, increase backoff
				backoff = w.increaseBackoff(backoff)
				w.backoffSleep(ctx, backoff)
				continue
			}

			// Reset backoff on successful task lease
			backoff = w.config.IdleBackoff

			logger.Debug("Leased tasks for processing",
				"worker_id", w.id,
				"task_count", len(lease.Tasks),
				"lease_id", lease.LeaseID,
			)

			// Process tasks concurrently
			w.processTasks(ctx, lease.Tasks)
		}
	}
}

// processTasks processes a batch of tasks concurrently
func (w *Worker) processTasks(ctx context.Context, tasks []*DeliveryTask) {
	for _, task := range tasks {
		task := task // Capture loop variable

		// Acquire semaphore slot
		select {
		case w.semaphore <- struct{}{}:
		case <-ctx.Done():
			return
		}

		w.wg.Add(1)
		go func() {
			defer func() {
				<-w.semaphore // Release semaphore slot
				w.wg.Done()
			}()

			w.processTask(ctx, task)
		}()
	}
}

// processTask processes a single task
func (w *Worker) processTask(ctx context.Context, task *DeliveryTask) {
	_ = observability.GetLogger(ctx)

	// Create task-specific context with timeout
	taskCtx, cancel := context.WithTimeout(ctx, w.config.ProcessTimeout)
	defer cancel()

	// Add task context for logging
	taskCtx = observability.WithEventID(taskCtx, task.EventID)
	taskCtx = observability.WithTenantID(taskCtx, task.TenantID)

	taskLogger := observability.GetLogger(taskCtx)
	taskLogger.Info("Processing delivery task",
		"task_id", task.ID,
		"attempt", task.Attempt+1,
		"endpoint_id", task.EndpointID,
		"event_type", getEventType(task),
	)

	startTime := time.Now()

	// Process the task
	err := w.processor.ProcessTask(taskCtx, task)

	processingTime := time.Since(startTime)

	if err != nil {
		taskLogger.Error("Task processing failed",
			"task_id", task.ID,
			"error", err,
			"processing_time", processingTime,
		)

		// Mark task as failed, which may schedule a retry
		if failErr := w.scheduler.FailTask(taskCtx, task.ID, err.Error()); failErr != nil {
			taskLogger.Error("Failed to mark task as failed", "error", failErr)
		}
	} else {
		taskLogger.Info("Task processing completed",
			"task_id", task.ID,
			"processing_time", processingTime,
		)

		// Mark task as completed
		if completeErr := w.scheduler.CompleteTask(taskCtx, task.ID); completeErr != nil {
			taskLogger.Error("Failed to mark task as completed", "error", completeErr)
		}
	}
}

// backoffSleep sleeps for the specified backoff duration
func (w *Worker) backoffSleep(ctx context.Context, duration time.Duration) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(duration):
		return
	}
}

// increaseBackoff increases the backoff duration with exponential growth
func (w *Worker) increaseBackoff(current time.Duration) time.Duration {
	next := current * 2
	if next > w.config.MaxIdleBackoff {
		return w.config.MaxIdleBackoff
	}
	return next
}

// getEventType safely extracts event type from task
func getEventType(task *DeliveryTask) string {
	if task.Event != nil {
		return task.Event.Type
	}
	return "unknown"
}

// WorkerPool manages multiple workers
type WorkerPool struct {
	workers []*Worker
	config  *WorkerPoolConfig
}

// WorkerPoolConfig contains worker pool configuration
type WorkerPoolConfig struct {
	WorkerCount  int           `json:"worker_count"`
	WorkerConfig *WorkerConfig `json:"worker_config"`
}

// DefaultWorkerPoolConfig returns default worker pool configuration
func DefaultWorkerPoolConfig() *WorkerPoolConfig {
	return &WorkerPoolConfig{
		WorkerCount:  3,
		WorkerConfig: DefaultWorkerConfig(),
	}
}

// NewWorkerPool creates a new worker pool
func NewWorkerPool(scheduler *Service, processor TaskProcessor, config *WorkerPoolConfig) *WorkerPool {
	if config == nil {
		config = DefaultWorkerPoolConfig()
	}

	workers := make([]*Worker, config.WorkerCount)
	for i := 0; i < config.WorkerCount; i++ {
		workerID := fmt.Sprintf("worker_%d", i+1)
		workers[i] = NewWorker(workerID, scheduler, processor, config.WorkerConfig)
	}

	return &WorkerPool{
		workers: workers,
		config:  config,
	}
}

// Start starts all workers in the pool
func (wp *WorkerPool) Start(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Starting worker pool", "worker_count", len(wp.workers))

	for _, worker := range wp.workers {
		if err := worker.Start(ctx); err != nil {
			return fmt.Errorf("failed to start worker %s: %w", worker.id, err)
		}
	}

	return nil
}

// Stop stops all workers in the pool
func (wp *WorkerPool) Stop(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Stopping worker pool", "worker_count", len(wp.workers))

	// Stop all workers concurrently
	var wg sync.WaitGroup
	errors := make(chan error, len(wp.workers))

	for _, worker := range wp.workers {
		wg.Add(1)
		go func(w *Worker) {
			defer wg.Done()
			if err := w.Stop(ctx); err != nil {
				errors <- fmt.Errorf("failed to stop worker %s: %w", w.id, err)
			}
		}(worker)
	}

	// Wait for all workers to stop
	wg.Wait()
	close(errors)

	// Collect any errors
	var lastError error
	for err := range errors {
		logger.Error("Worker stop error", "error", err)
		lastError = err
	}

	if lastError != nil {
		return lastError
	}

	logger.Info("Worker pool stopped successfully")
	return nil
}

// GetWorkers returns all workers in the pool
func (wp *WorkerPool) GetWorkers() []*Worker {
	return wp.workers
}

// GetRunningWorkers returns currently running workers
func (wp *WorkerPool) GetRunningWorkers() []*Worker {
	var running []*Worker
	for _, worker := range wp.workers {
		if worker.IsRunning() {
			running = append(running, worker)
		}
	}
	return running
}
