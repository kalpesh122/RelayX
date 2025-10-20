package delivery

import (
	"context"
	"fmt"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/scheduler"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/internal/storage/redis"
	"github.com/relayx/pkg/types"
)

// DeliveryProcessor handles the complete webhook delivery flow
type DeliveryProcessor struct {
	db             *pg.DB
	redis          *redis.Client
	webhookClient  *WebhookClient
	circuitBreaker *CircuitBreaker
	concurrency    *ConcurrencyManager
	recorder       *DeliveryRecorder
	seeder         *scheduler.Seeder
	config         *ProcessorConfig
}

// ProcessorConfig contains delivery processor configuration
type ProcessorConfig struct {
	MaxRetries           int                   `json:"max_retries"`
	DefaultTimeout       time.Duration         `json:"default_timeout"`
	ConcurrencyConfig    *ConcurrencyConfig    `json:"concurrency_config"`
	CircuitBreakerConfig *CircuitBreakerConfig `json:"circuit_breaker_config"`
	RecorderConfig       *RecorderConfig       `json:"recorder_config"`
	ClientConfig         *ClientConfig         `json:"client_config"`
}

// DefaultProcessorConfig returns default processor configuration
func DefaultProcessorConfig() *ProcessorConfig {
	return &ProcessorConfig{
		MaxRetries:           5,
		DefaultTimeout:       30 * time.Second,
		ConcurrencyConfig:    DefaultConcurrencyConfig(),
		CircuitBreakerConfig: DefaultCircuitBreakerConfig(),
		RecorderConfig:       DefaultRecorderConfig(),
		ClientConfig:         DefaultClientConfig(),
	}
}

// NewDeliveryProcessor creates a new delivery processor
func NewDeliveryProcessor(db *pg.DB, redis *redis.Client, config *ProcessorConfig) *DeliveryProcessor {
	if config == nil {
		config = DefaultProcessorConfig()
	}

	return &DeliveryProcessor{
		db:             db,
		redis:          redis,
		webhookClient:  NewWebhookClient(config.ClientConfig),
		circuitBreaker: NewCircuitBreaker(db, config.CircuitBreakerConfig),
		concurrency:    NewConcurrencyManager(redis, config.ConcurrencyConfig),
		recorder:       NewDeliveryRecorder(db, config.RecorderConfig),
		seeder:         scheduler.NewSeeder(db),
		config:         config,
	}
}

// ProcessTask processes a delivery task - implements scheduler.TaskProcessor interface
func (dp *DeliveryProcessor) ProcessTask(ctx context.Context, task *scheduler.DeliveryTask) error {
	logger := observability.GetLogger(ctx)

	logger.Info("Processing delivery task",
		"task_id", task.ID,
		"event_id", task.EventID,
		"endpoint_id", task.EndpointID,
		"attempt", task.Attempt+1,
	)

	// Load complete task data (event, subscription, endpoint)
	deliveryReq, err := dp.loadDeliveryRequest(ctx, task)
	if err != nil {
		return fmt.Errorf("failed to load delivery request data: %w", err)
	}

	// Check circuit breaker
	canExecute, err := dp.circuitBreaker.CanExecute(ctx, deliveryReq.Endpoint.ID)
	if err != nil {
		logger.Error("Circuit breaker check failed", "error", err)
		// Continue with delivery but log the error
	} else if !canExecute {
		logger.Info("Circuit breaker is open - skipping delivery",
			"endpoint_id", deliveryReq.Endpoint.ID)
		return fmt.Errorf("circuit breaker is open for endpoint %s", deliveryReq.Endpoint.ID)
	}

	// Acquire concurrency slot
	slot, err := dp.concurrency.AcquireForEndpoint(ctx, deliveryReq.Endpoint.ID, deliveryReq.Endpoint.Concurrency)
	if err != nil {
		logger.Info("Failed to acquire concurrency slot - will retry later", "error", err)
		return fmt.Errorf("concurrency limit reached: %w", err)
	}
	defer func() {
		if releaseErr := slot.Release(ctx); releaseErr != nil {
			logger.Error("Failed to release concurrency slot", "error", releaseErr)
		}
	}()

	logger.Debug("Acquired concurrency slot",
		"endpoint_id", deliveryReq.Endpoint.ID,
		"slot_id", slot.SlotID)

	// Execute webhook delivery
	result, err := dp.webhookClient.DeliverWebhook(ctx, deliveryReq)
	if err != nil {
		logger.Error("Webhook delivery failed", "error", err)
		dp.circuitBreaker.RecordFailure(ctx, deliveryReq.Endpoint.ID, "delivery_error")
		return fmt.Errorf("webhook delivery failed: %w", err)
	}

	// Record delivery attempt
	if result.Success {
		dp.circuitBreaker.RecordSuccess(ctx, deliveryReq.Endpoint.ID)
		if err := dp.recorder.RecordSuccessfulDelivery(ctx, deliveryReq, result); err != nil {
			logger.Error("Failed to record successful delivery", "error", err)
		}

		logger.Info("Webhook delivery succeeded",
			"event_id", deliveryReq.Event.ID,
			"endpoint_id", deliveryReq.Endpoint.ID,
			"status_code", result.StatusCode,
			"duration", result.Duration,
		)

		return nil // Success - task will be marked as completed
	} else {
		dp.circuitBreaker.RecordFailure(ctx, deliveryReq.Endpoint.ID, result.ErrorType)
		if err := dp.recorder.RecordFailedDelivery(ctx, deliveryReq, result); err != nil {
			logger.Error("Failed to record failed delivery", "error", err)
		}

		logger.Warn("Webhook delivery failed",
			"event_id", deliveryReq.Event.ID,
			"endpoint_id", deliveryReq.Endpoint.ID,
			"status_code", result.StatusCode,
			"error_type", result.ErrorType,
			"error", result.Error,
			"duration", result.Duration,
		)

		// Determine if this should be retried
		if dp.webhookClient.IsRetryableError(result) {
			return fmt.Errorf("delivery failed with retryable error: %s", result.Error)
		} else {
			// Non-retryable error - move to DLQ immediately
			return dp.moveToDLQ(ctx, deliveryReq, "non_retryable_error", result.Error)
		}
	}
}

// loadDeliveryRequest loads all necessary data for a delivery request
func (dp *DeliveryProcessor) loadDeliveryRequest(ctx context.Context, task *scheduler.DeliveryTask) (*DeliveryRequest, error) {
	// Load event
	event, err := dp.loadEvent(ctx, task.EventID)
	if err != nil {
		return nil, fmt.Errorf("failed to load event: %w", err)
	}

	// Load subscription
	subscription, err := dp.loadSubscription(ctx, task.SubscriptionID)
	if err != nil {
		return nil, fmt.Errorf("failed to load subscription: %w", err)
	}

	// Load endpoint
	endpoint, err := dp.loadEndpoint(ctx, task.EndpointID)
	if err != nil {
		return nil, fmt.Errorf("failed to load endpoint: %w", err)
	}

	// Transform event payload according to subscription
	payload, err := dp.seeder.TransformEventForDelivery(ctx, event, subscription)
	if err != nil {
		return nil, fmt.Errorf("failed to transform event payload: %w", err)
	}

	return &DeliveryRequest{
		Event:        event,
		Subscription: subscription,
		Endpoint:     endpoint,
		Payload:      payload,
		AttemptID:    fmt.Sprintf("%s:%d", task.ID, task.Attempt+1),
		AttemptNo:    task.Attempt + 1,
	}, nil
}

// loadEvent loads an event from the database
func (dp *DeliveryProcessor) loadEvent(ctx context.Context, eventID string) (*types.Event, error) {
	query := `
		SELECT id, tenant_id, type, source, payload, idempotency_key, received_at
		FROM events
		WHERE id = $1
	`

	event := &types.Event{}
	err := dp.db.Pool().QueryRow(ctx, query, eventID).Scan(
		&event.ID,
		&event.TenantID,
		&event.Type,
		&event.Source,
		&event.Payload,
		&event.IdempotencyKey,
		&event.ReceivedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to load event %s: %w", eventID, err)
	}

	return event, nil
}

// loadSubscription loads a subscription from the database
func (dp *DeliveryProcessor) loadSubscription(ctx context.Context, subscriptionID string) (*types.Subscription, error) {
	query := `
		SELECT id, tenant_id, sink_type, endpoint_id, queue_cfg, topic,
		       event_types, filters, transform, shard_key_path, status, created_at
		FROM subscriptions
		WHERE id = $1
	`

	subscription := &types.Subscription{}
	err := dp.db.Pool().QueryRow(ctx, query, subscriptionID).Scan(
		&subscription.ID,
		&subscription.TenantID,
		&subscription.SinkType,
		&subscription.EndpointID,
		&subscription.QueueCfg,
		&subscription.Topic,
		&subscription.EventTypes,
		&subscription.Filters,
		&subscription.Transform,
		&subscription.ShardKeyPath,
		&subscription.Status,
		&subscription.CreatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to load subscription %s: %w", subscriptionID, err)
	}

	return subscription, nil
}

// loadEndpoint loads an endpoint from the database
func (dp *DeliveryProcessor) loadEndpoint(ctx context.Context, endpointID string) (*types.Endpoint, error) {
	query := `
		SELECT id, tenant_id, url, auth_type, auth_config, timeout_s,
		       concurrency, backoff, status, created_at
		FROM endpoints
		WHERE id = $1
	`

	endpoint := &types.Endpoint{}
	err := dp.db.Pool().QueryRow(ctx, query, endpointID).Scan(
		&endpoint.ID,
		&endpoint.TenantID,
		&endpoint.URL,
		&endpoint.AuthType,
		&endpoint.AuthConfig,
		&endpoint.TimeoutS,
		&endpoint.Concurrency,
		&endpoint.Backoff,
		&endpoint.Status,
		&endpoint.CreatedAt,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to load endpoint %s: %w", endpointID, err)
	}

	return endpoint, nil
}

// moveToDLQ moves a failed delivery to the dead letter queue
func (dp *DeliveryProcessor) moveToDLQ(ctx context.Context, req *DeliveryRequest, reason, errorDetail string) error {
	logger := observability.GetLogger(ctx)

	// Insert into DLQ
	query := `
		INSERT INTO dlq_items (tenant_id, event_id, subscription_id, endpoint_id, reason, error_detail, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err := dp.db.Pool().Exec(ctx, query,
		req.Event.TenantID,
		req.Event.ID,
		req.Subscription.ID,
		req.Endpoint.ID,
		reason,
		errorDetail,
		time.Now(),
	)

	if err != nil {
		return fmt.Errorf("failed to insert DLQ item: %w", err)
	}

	logger.Warn("Moved delivery to DLQ",
		"event_id", req.Event.ID,
		"endpoint_id", req.Endpoint.ID,
		"reason", reason,
	)

	// Return a special error type to indicate DLQ insertion
	return &DLQError{
		EventID:     req.Event.ID,
		EndpointID:  req.Endpoint.ID,
		Reason:      reason,
		ErrorDetail: errorDetail,
	}
}

// GetStats returns delivery processor statistics
func (dp *DeliveryProcessor) GetStats(ctx context.Context) (map[string]interface{}, error) {
	circuitBreakerStats, err := dp.circuitBreaker.GetStats(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get circuit breaker stats: %w", err)
	}

	return map[string]interface{}{
		"circuit_breaker": circuitBreakerStats,
		"webhook_client":  dp.webhookClient.GetConnectionStats(),
		"config": map[string]interface{}{
			"max_retries":     dp.config.MaxRetries,
			"default_timeout": dp.config.DefaultTimeout.String(),
		},
	}, nil
}

// Close cleanly shuts down the delivery processor
func (dp *DeliveryProcessor) Close() error {
	// Close webhook client
	if err := dp.webhookClient.Close(); err != nil {
		return fmt.Errorf("failed to close webhook client: %w", err)
	}

	// Close circuit breaker background processes
	dp.circuitBreaker.Close()

	return nil
}

// DLQError represents an error that resulted in DLQ insertion
type DLQError struct {
	EventID     string
	EndpointID  string
	Reason      string
	ErrorDetail string
}

func (e *DLQError) Error() string {
	return fmt.Sprintf("delivery moved to DLQ: %s (event: %s, endpoint: %s)", e.Reason, e.EventID, e.EndpointID)
}

// IsDLQError checks if an error is a DLQ error
func IsDLQError(err error) bool {
	_, ok := err.(*DLQError)
	return ok
}

// DeliveryService provides high-level delivery management
type DeliveryService struct {
	processor  *DeliveryProcessor
	workerPool *scheduler.WorkerPool
	scheduler  *scheduler.Service
	config     *DeliveryServiceConfig
}

// DeliveryServiceConfig contains delivery service configuration
type DeliveryServiceConfig struct {
	WorkerPoolConfig *scheduler.WorkerPoolConfig `json:"worker_pool_config"`
	ProcessorConfig  *ProcessorConfig            `json:"processor_config"`
}

// DefaultDeliveryServiceConfig returns default service configuration
func DefaultDeliveryServiceConfig() *DeliveryServiceConfig {
	return &DeliveryServiceConfig{
		WorkerPoolConfig: scheduler.DefaultWorkerPoolConfig(),
		ProcessorConfig:  DefaultProcessorConfig(),
	}
}

// NewDeliveryService creates a new delivery service
func NewDeliveryService(
	db *pg.DB,
	redis *redis.Client,
	schedulerService *scheduler.Service,
	config *DeliveryServiceConfig,
) *DeliveryService {
	if config == nil {
		config = DefaultDeliveryServiceConfig()
	}

	processor := NewDeliveryProcessor(db, redis, config.ProcessorConfig)
	workerPool := scheduler.NewWorkerPool(schedulerService, processor, config.WorkerPoolConfig)

	return &DeliveryService{
		processor:  processor,
		workerPool: workerPool,
		scheduler:  schedulerService,
		config:     config,
	}
}

// Start starts the delivery service
func (ds *DeliveryService) Start(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Starting delivery service")

	return ds.workerPool.Start(ctx)
}

// Stop stops the delivery service
func (ds *DeliveryService) Stop(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Stopping delivery service")

	// Stop worker pool
	if err := ds.workerPool.Stop(ctx); err != nil {
		return fmt.Errorf("failed to stop worker pool: %w", err)
	}

	// Close processor
	if err := ds.processor.Close(); err != nil {
		return fmt.Errorf("failed to close processor: %w", err)
	}

	return nil
}

// GetProcessor returns the underlying processor
func (ds *DeliveryService) GetProcessor() *DeliveryProcessor {
	return ds.processor
}

// GetWorkerPool returns the worker pool
func (ds *DeliveryService) GetWorkerPool() *scheduler.WorkerPool {
	return ds.workerPool
}
