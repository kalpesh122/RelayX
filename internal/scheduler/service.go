package scheduler

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/internal/storage/redis"
	"github.com/relayx/pkg/types"
)

// Service handles task scheduling and leasing for delivery workers
type Service struct {
	db         *pg.DB
	redis      *redis.Client
	config     *Config
	workerID   string
	shutdownCh chan struct{}
}

// Config contains scheduler configuration
type Config struct {
	// Task leasing
	LeaseDuration      time.Duration `json:"lease_duration"`
	LeaseRenewInterval time.Duration `json:"lease_renew_interval"`
	MaxTasksPerLease   int           `json:"max_tasks_per_lease"`

	// Retry configuration
	MaxRetries        int           `json:"max_retries"`
	InitialRetryDelay time.Duration `json:"initial_retry_delay"`
	MaxRetryDelay     time.Duration `json:"max_retry_delay"`
	RetryMultiplier   float64       `json:"retry_multiplier"`
	RetryJitter       float64       `json:"retry_jitter"`

	// Fairness and performance
	TenantBatchSize  int           `json:"tenant_batch_size"`
	ScheduleInterval time.Duration `json:"schedule_interval"`
	CleanupInterval  time.Duration `json:"cleanup_interval"`

	// Circuit breaker thresholds
	FailureThreshold  int           `json:"failure_threshold"`
	RecoveryThreshold int           `json:"recovery_threshold"`
	CircuitTimeout    time.Duration `json:"circuit_timeout"`
}

// DefaultConfig returns default scheduler configuration
func DefaultConfig() *Config {
	return &Config{
		LeaseDuration:      5 * time.Minute,
		LeaseRenewInterval: 2 * time.Minute,
		MaxTasksPerLease:   100,

		MaxRetries:        5,
		InitialRetryDelay: 30 * time.Second,
		MaxRetryDelay:     30 * time.Minute,
		RetryMultiplier:   2.0,
		RetryJitter:       0.1,

		TenantBatchSize:  50,
		ScheduleInterval: 1 * time.Second,
		CleanupInterval:  5 * time.Minute,

		FailureThreshold:  10,
		RecoveryThreshold: 5,
		CircuitTimeout:    1 * time.Minute,
	}
}

// NewService creates a new scheduler service
func NewService(db *pg.DB, redisClient *redis.Client, config *Config) *Service {
	if config == nil {
		config = DefaultConfig()
	}

	// Generate unique worker ID
	workerID := fmt.Sprintf("worker_%s_%d", types.NewULID().String()[:8], time.Now().Unix())

	return &Service{
		db:         db,
		redis:      redisClient,
		config:     config,
		workerID:   workerID,
		shutdownCh: make(chan struct{}),
	}
}

// DeliveryTask represents a task to be processed
type DeliveryTask struct {
	ID             string    `json:"id" db:"id"`
	TenantID       string    `json:"tenant_id" db:"tenant_id"`
	EventID        string    `json:"event_id" db:"event_id"`
	SubscriptionID string    `json:"subscription_id" db:"subscription_id"`
	EndpointID     string    `json:"endpoint_id" db:"endpoint_id"`
	Attempt        int       `json:"attempt" db:"attempt"`
	Status         string    `json:"status" db:"status"`
	ScheduledFor   time.Time `json:"scheduled_for" db:"scheduled_for"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time `json:"updated_at" db:"updated_at"`

	// Populated from joins
	Event        *types.Event        `json:"event,omitempty"`
	Subscription *types.Subscription `json:"subscription,omitempty"`
	Endpoint     *types.Endpoint     `json:"endpoint,omitempty"`
}

// TaskLease represents a batch of leased tasks
type TaskLease struct {
	WorkerID  string          `json:"worker_id"`
	Tasks     []*DeliveryTask `json:"tasks"`
	LeasedAt  time.Time       `json:"leased_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	LeaseID   string          `json:"lease_id"`
}

// Start begins the scheduler service
func (s *Service) Start(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Starting scheduler service", "worker_id", s.workerID)

	// Start background goroutines
	go s.scheduleLoop(ctx)
	go s.cleanupLoop(ctx)
	go s.leaseRenewalLoop(ctx)

	return nil
}

// Stop gracefully stops the scheduler service
func (s *Service) Stop(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Stopping scheduler service", "worker_id", s.workerID)

	close(s.shutdownCh)

	// Release any active leases
	if err := s.releaseAllLeases(ctx); err != nil {
		logger.Error("Failed to release leases during shutdown", "error", err)
	}

	return nil
}

// LeaseTasks leases a batch of tasks for processing using SKIP LOCKED
func (s *Service) LeaseTasks(ctx context.Context, limit int) (*TaskLease, error) {
	logger := observability.GetLogger(ctx)

	if limit <= 0 {
		limit = s.config.MaxTasksPerLease
	}
	if limit > s.config.MaxTasksPerLease {
		limit = s.config.MaxTasksPerLease
	}

	// Begin transaction
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	now := time.Now()
	expiresAt := now.Add(s.config.LeaseDuration)
	leaseID := types.NewULID().String()

	// Use SKIP LOCKED for efficient task leasing with fairness across tenants
	query := `
		WITH available_tasks AS (
			SELECT dt.id, dt.tenant_id, dt.event_id, dt.subscription_id, dt.endpoint_id,
			       dt.attempt, dt.status, dt.scheduled_for, dt.created_at, dt.updated_at,
			       ROW_NUMBER() OVER (PARTITION BY dt.tenant_id ORDER BY dt.scheduled_for ASC) as tenant_rank
			FROM delivery_tasks dt
			WHERE dt.status = 'pending' 
			  AND dt.scheduled_for <= $1
			  AND NOT EXISTS (
			      SELECT 1 FROM circuit_breaker_state cb 
			      WHERE cb.endpoint_id = dt.endpoint_id AND cb.state = 'open'
			  )
			ORDER BY dt.scheduled_for ASC
			FOR UPDATE SKIP LOCKED
		),
		fair_tasks AS (
			SELECT * FROM available_tasks 
			WHERE tenant_rank <= $2
			LIMIT $3
		)
		UPDATE delivery_tasks dt SET
			status = 'processing',
			updated_at = $4
		FROM fair_tasks ft
		WHERE dt.id = ft.id
		RETURNING dt.id, dt.tenant_id, dt.event_id, dt.subscription_id, dt.endpoint_id,
		          dt.attempt, dt.status, dt.scheduled_for, dt.created_at, dt.updated_at
	`

	rows, err := tx.Query(ctx, query, now, s.config.TenantBatchSize, limit, now)
	if err != nil {
		return nil, fmt.Errorf("failed to lease tasks: %w", err)
	}
	defer rows.Close()

	var tasks []*DeliveryTask
	for rows.Next() {
		task := &DeliveryTask{}
		err := rows.Scan(
			&task.ID, &task.TenantID, &task.EventID, &task.SubscriptionID, &task.EndpointID,
			&task.Attempt, &task.Status, &task.ScheduledFor, &task.CreatedAt, &task.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan task: %w", err)
		}
		tasks = append(tasks, task)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating tasks: %w", err)
	}

	if len(tasks) == 0 {
		return nil, nil // No tasks available
	}

	// Store lease information in Redis for renewal and cleanup
	leaseKey := fmt.Sprintf("lease:%s:%s", s.workerID, leaseID)
	taskIDs := make([]string, len(tasks))
	for i, task := range tasks {
		taskIDs[i] = task.ID
	}

	leaseData := map[string]interface{}{
		"worker_id":  s.workerID,
		"lease_id":   leaseID,
		"task_count": len(tasks),
		"task_ids":   fmt.Sprintf("%v", taskIDs), // Simple serialization
		"leased_at":  now.Unix(),
		"expires_at": expiresAt.Unix(),
	}

	pipe := s.redis.Client().Pipeline()
	pipe.HMSet(ctx, leaseKey, leaseData)
	pipe.Expire(ctx, leaseKey, s.config.LeaseDuration+time.Minute) // Extra buffer
	_, err = pipe.Exec(ctx)
	if err != nil {
		logger.Error("Failed to store lease in Redis", "error", err)
		// Continue anyway - the database state is authoritative
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit task lease: %w", err)
	}

	// Enrich tasks with related data
	if err := s.enrichTasks(ctx, tasks); err != nil {
		logger.Error("Failed to enrich tasks", "error", err)
		// Continue with basic task data
	}

	lease := &TaskLease{
		WorkerID:  s.workerID,
		Tasks:     tasks,
		LeasedAt:  now,
		ExpiresAt: expiresAt,
		LeaseID:   leaseID,
	}

	logger.Info("Leased tasks for processing",
		"lease_id", leaseID,
		"task_count", len(tasks),
		"worker_id", s.workerID,
		"expires_at", expiresAt,
	)

	return lease, nil
}

// enrichTasks populates task data with event, subscription, and endpoint information
func (s *Service) enrichTasks(ctx context.Context, tasks []*DeliveryTask) error {
	if len(tasks) == 0 {
		return nil
	}

	// Collect unique IDs for batch queries
	eventIDs := make(map[string]bool)
	subscriptionIDs := make(map[string]bool)
	endpointIDs := make(map[string]bool)

	for _, task := range tasks {
		eventIDs[task.EventID] = true
		subscriptionIDs[task.SubscriptionID] = true
		endpointIDs[task.EndpointID] = true
	}

	// Query events
	events := make(map[string]*types.Event)
	if len(eventIDs) > 0 {
		eventIDList := make([]string, 0, len(eventIDs))
		for id := range eventIDs {
			eventIDList = append(eventIDList, id)
		}

		// Use ANY() for efficient IN clause
		query := `
			SELECT id, tenant_id, type, source, payload, idempotency_key, received_at
			FROM events WHERE id = ANY($1)
		`

		rows, err := s.db.Pool().Query(ctx, query, eventIDList)
		if err != nil {
			return fmt.Errorf("failed to query events: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			event := &types.Event{}
			err := rows.Scan(
				&event.ID, &event.TenantID, &event.Type, &event.Source,
				&event.Payload, &event.IdempotencyKey, &event.ReceivedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to scan event: %w", err)
			}
			events[event.ID] = event
		}
	}

	// Query subscriptions
	subscriptions := make(map[string]*types.Subscription)
	if len(subscriptionIDs) > 0 {
		subscriptionIDList := make([]string, 0, len(subscriptionIDs))
		for id := range subscriptionIDs {
			subscriptionIDList = append(subscriptionIDList, id)
		}

		query := `
			SELECT id, tenant_id, sink_type, endpoint_id, queue_cfg, topic,
			       event_types, filters, transform, shard_key_path, status, created_at
			FROM subscriptions WHERE id = ANY($1)
		`

		rows, err := s.db.Pool().Query(ctx, query, subscriptionIDList)
		if err != nil {
			return fmt.Errorf("failed to query subscriptions: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			sub := &types.Subscription{}
			err := rows.Scan(
				&sub.ID, &sub.TenantID, &sub.SinkType, &sub.EndpointID,
				&sub.QueueCfg, &sub.Topic, &sub.EventTypes, &sub.Filters,
				&sub.Transform, &sub.ShardKeyPath, &sub.Status, &sub.CreatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to scan subscription: %w", err)
			}
			subscriptions[sub.ID] = sub
		}
	}

	// Query endpoints
	endpoints := make(map[string]*types.Endpoint)
	if len(endpointIDs) > 0 {
		endpointIDList := make([]string, 0, len(endpointIDs))
		for id := range endpointIDs {
			endpointIDList = append(endpointIDList, id)
		}

		query := `
			SELECT id, tenant_id, url, auth_type, auth_config, timeout_s, 
			       concurrency, backoff, status, created_at
			FROM endpoints WHERE id = ANY($1)
		`

		rows, err := s.db.Pool().Query(ctx, query, endpointIDList)
		if err != nil {
			return fmt.Errorf("failed to query endpoints: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			endpoint := &types.Endpoint{}
			err := rows.Scan(
				&endpoint.ID, &endpoint.TenantID, &endpoint.URL, &endpoint.AuthType,
				&endpoint.AuthConfig, &endpoint.TimeoutS, &endpoint.Concurrency,
				&endpoint.Backoff, &endpoint.Status, &endpoint.CreatedAt,
			)
			if err != nil {
				return fmt.Errorf("failed to scan endpoint: %w", err)
			}
			endpoints[endpoint.ID] = endpoint
		}
	}

	// Attach related data to tasks
	for _, task := range tasks {
		if event, exists := events[task.EventID]; exists {
			task.Event = event
		}
		if subscription, exists := subscriptions[task.SubscriptionID]; exists {
			task.Subscription = subscription
		}
		if endpoint, exists := endpoints[task.EndpointID]; exists {
			task.Endpoint = endpoint
		}
	}

	return nil
}

// CompleteTask marks a task as completed successfully
func (s *Service) CompleteTask(ctx context.Context, taskID string) error {
	query := `
		UPDATE delivery_tasks 
		SET status = 'completed', updated_at = $1
		WHERE id = $2 AND status = 'processing'
	`

	result, err := s.db.Pool().Exec(ctx, query, time.Now(), taskID)
	if err != nil {
		return fmt.Errorf("failed to complete task: %w", err)
	}

	if result.RowsAffected() == 0 {
		return fmt.Errorf("task not found or not in processing state")
	}

	observability.GetLogger(ctx).Info("Task completed successfully", "task_id", taskID)
	return nil
}

// FailTask marks a task as failed and schedules retry if applicable
func (s *Service) FailTask(ctx context.Context, taskID string, errorMsg string) error {
	logger := observability.GetLogger(ctx)

	// Begin transaction for atomic retry scheduling
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Get current task state
	var task DeliveryTask
	var endpointID string
	query := `
		SELECT id, tenant_id, event_id, subscription_id, endpoint_id, attempt, scheduled_for
		FROM delivery_tasks 
		WHERE id = $1 AND status = 'processing'
	`

	err = tx.QueryRow(ctx, query, taskID).Scan(
		&task.ID, &task.TenantID, &task.EventID, &task.SubscriptionID,
		&endpointID, &task.Attempt, &task.ScheduledFor,
	)
	if err != nil {
		return fmt.Errorf("failed to get task for retry: %w", err)
	}

	task.EndpointID = endpointID

	// Determine if we should retry
	shouldRetry := task.Attempt < s.config.MaxRetries
	var nextStatus string
	var nextScheduledFor *time.Time

	if shouldRetry {
		nextStatus = "pending"
		nextAttempt := task.Attempt + 1
		delay := s.calculateRetryDelay(nextAttempt)
		scheduledFor := time.Now().Add(delay)
		nextScheduledFor = &scheduledFor

		logger.Info("Scheduling task retry",
			"task_id", taskID,
			"attempt", nextAttempt,
			"delay", delay,
			"error", errorMsg,
		)
	} else {
		nextStatus = "failed"
		logger.Warn("Task exceeded max retries",
			"task_id", taskID,
			"max_retries", s.config.MaxRetries,
			"error", errorMsg,
		)
	}

	// Update task status
	updateQuery := `
		UPDATE delivery_tasks 
		SET status = $1, attempt = attempt + 1, scheduled_for = COALESCE($2, scheduled_for), updated_at = $3
		WHERE id = $4
	`

	_, err = tx.Exec(ctx, updateQuery, nextStatus, nextScheduledFor, time.Now(), taskID)
	if err != nil {
		return fmt.Errorf("failed to update failed task: %w", err)
	}

	// Record delivery attempt
	attemptQuery := `
		INSERT INTO delivery_attempts (
			event_id, tenant_id, subscription_id, endpoint_id, attempt_no,
			status, error_kind, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`

	_, err = tx.Exec(ctx, attemptQuery,
		task.EventID, task.TenantID, task.SubscriptionID, task.EndpointID,
		task.Attempt+1, "fail", errorMsg, time.Now(),
	)
	if err != nil {
		logger.Error("Failed to record delivery attempt", "error", err)
		// Don't fail the whole operation for this
	}

	// Update circuit breaker state
	if err := s.updateCircuitBreakerOnFailure(ctx, tx, task.EndpointID); err != nil {
		logger.Error("Failed to update circuit breaker", "error", err)
		// Don't fail the whole operation for this
	}

	// If task failed permanently, add to DLQ
	if !shouldRetry {
		dlqQuery := `
			INSERT INTO dlq_items (tenant_id, event_id, subscription_id, endpoint_id, reason, error_detail, created_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
		`

		_, err = tx.Exec(ctx, dlqQuery,
			task.TenantID, task.EventID, task.SubscriptionID, task.EndpointID,
			"max_retries_exceeded", errorMsg, time.Now(),
		)
		if err != nil {
			logger.Error("Failed to add task to DLQ", "error", err)
			// Don't fail the whole operation for this
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit task failure: %w", err)
	}

	return nil
}

// calculateRetryDelay calculates exponential backoff delay with jitter
func (s *Service) calculateRetryDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return s.config.InitialRetryDelay
	}

	// Exponential backoff: delay = initial * multiplier^(attempt-1)
	delay := float64(s.config.InitialRetryDelay) * math.Pow(s.config.RetryMultiplier, float64(attempt-1))

	// Apply maximum delay cap
	if delay > float64(s.config.MaxRetryDelay) {
		delay = float64(s.config.MaxRetryDelay)
	}

	// Add jitter to prevent thundering herd
	if s.config.RetryJitter > 0 {
		jitter := delay * s.config.RetryJitter * (rand.Float64()*2 - 1) // [-jitter, +jitter]
		delay += jitter
	}

	// Ensure minimum delay
	if delay < float64(s.config.InitialRetryDelay) {
		delay = float64(s.config.InitialRetryDelay)
	}

	return time.Duration(delay)
}

// updateCircuitBreakerOnFailure updates circuit breaker state after endpoint failure
func (s *Service) updateCircuitBreakerOnFailure(ctx context.Context, tx pg.Tx, endpointID string) error {
	// Increment failure count and check if we should open the circuit
	query := `
		INSERT INTO circuit_breaker_state (endpoint_id, state, failure_count, last_failure_at, updated_at)
		VALUES ($1, 'closed', 1, $2, $2)
		ON CONFLICT (endpoint_id) DO UPDATE SET
			failure_count = circuit_breaker_state.failure_count + 1,
			last_failure_at = $2,
			updated_at = $2,
			state = CASE 
				WHEN circuit_breaker_state.failure_count + 1 >= $3 THEN 'open'
				ELSE circuit_breaker_state.state
			END,
			next_attempt_at = CASE 
				WHEN circuit_breaker_state.failure_count + 1 >= $3 THEN $4
				ELSE circuit_breaker_state.next_attempt_at
			END
	`

	now := time.Now()
	nextAttempt := now.Add(s.config.CircuitTimeout)

	_, err := tx.Exec(ctx, query, endpointID, now, s.config.FailureThreshold, nextAttempt)
	return err
}

// scheduleLoop runs the main scheduling loop
func (s *Service) scheduleLoop(ctx context.Context) {
	logger := observability.GetLogger(ctx)
	ticker := time.NewTicker(s.config.ScheduleInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.shutdownCh:
			return
		case <-ticker.C:
			// The main scheduling happens via LeaseTasks calls from workers
			// This loop can handle background tasks like circuit breaker recovery
			if err := s.attemptCircuitBreakerRecovery(ctx); err != nil {
				logger.Error("Circuit breaker recovery failed", "error", err)
			}
		}
	}
}

// attemptCircuitBreakerRecovery attempts to recover open circuit breakers
func (s *Service) attemptCircuitBreakerRecovery(ctx context.Context) error {
	now := time.Now()
	query := `
		UPDATE circuit_breaker_state 
		SET state = 'half_open', updated_at = $1
		WHERE state = 'open' AND next_attempt_at <= $1
	`

	result, err := s.db.Pool().Exec(ctx, query, now)
	if err != nil {
		return fmt.Errorf("failed to update circuit breaker states: %w", err)
	}

	if result.RowsAffected() > 0 {
		observability.GetLogger(ctx).Info("Circuit breakers transitioned to half-open",
			"count", result.RowsAffected())
	}

	return nil
}

// cleanupLoop runs periodic cleanup tasks
func (s *Service) cleanupLoop(ctx context.Context) {
	logger := observability.GetLogger(ctx)
	ticker := time.NewTicker(s.config.CleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.shutdownCh:
			return
		case <-ticker.C:
			if err := s.cleanupExpiredLeases(ctx); err != nil {
				logger.Error("Lease cleanup failed", "error", err)
			}
			if err := s.cleanupOldTasks(ctx); err != nil {
				logger.Error("Task cleanup failed", "error", err)
			}
		}
	}
}

// cleanupExpiredLeases releases expired task leases
func (s *Service) cleanupExpiredLeases(ctx context.Context) error {
	now := time.Now()

	// Reset tasks that have expired leases back to pending
	query := `
		UPDATE delivery_tasks 
		SET status = 'pending', updated_at = $1
		WHERE status = 'processing' 
		  AND updated_at < $2
	`

	expiredCutoff := now.Add(-s.config.LeaseDuration)
	result, err := s.db.Pool().Exec(ctx, query, now, expiredCutoff)
	if err != nil {
		return fmt.Errorf("failed to cleanup expired leases: %w", err)
	}

	if result.RowsAffected() > 0 {
		observability.GetLogger(ctx).Warn("Released expired task leases",
			"count", result.RowsAffected())
	}

	return nil
}

// cleanupOldTasks removes old completed and failed tasks
func (s *Service) cleanupOldTasks(ctx context.Context) error {
	// Keep completed tasks for 7 days, failed tasks for 30 days
	completedCutoff := time.Now().Add(-7 * 24 * time.Hour)
	failedCutoff := time.Now().Add(-30 * 24 * time.Hour)

	// Delete old completed tasks
	query := `
		DELETE FROM delivery_tasks 
		WHERE status = 'completed' AND updated_at < $1
	`

	result, err := s.db.Pool().Exec(ctx, query, completedCutoff)
	if err != nil {
		return fmt.Errorf("failed to cleanup completed tasks: %w", err)
	}

	completedCount := result.RowsAffected()

	// Delete old failed tasks
	query = `
		DELETE FROM delivery_tasks 
		WHERE status = 'failed' AND updated_at < $1
	`

	result, err = s.db.Pool().Exec(ctx, query, failedCutoff)
	if err != nil {
		return fmt.Errorf("failed to cleanup failed tasks: %w", err)
	}

	failedCount := result.RowsAffected()

	if completedCount > 0 || failedCount > 0 {
		observability.GetLogger(ctx).Info("Cleaned up old tasks",
			"completed_count", completedCount,
			"failed_count", failedCount,
		)
	}

	return nil
}

// leaseRenewalLoop renews active leases
func (s *Service) leaseRenewalLoop(ctx context.Context) {
	logger := observability.GetLogger(ctx)
	ticker := time.NewTicker(s.config.LeaseRenewInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.shutdownCh:
			return
		case <-ticker.C:
			if err := s.renewActiveLeases(ctx); err != nil {
				logger.Error("Lease renewal failed", "error", err)
			}
		}
	}
}

// renewActiveLeases extends the lease for tasks this worker is still processing
func (s *Service) renewActiveLeases(ctx context.Context) error {
	// Find active leases for this worker in Redis
	pattern := fmt.Sprintf("lease:%s:*", s.workerID)
	keys, err := s.redis.Client().Keys(ctx, pattern).Result()
	if err != nil {
		return fmt.Errorf("failed to find lease keys: %w", err)
	}

	now := time.Now()
	renewedCount := 0

	for _, key := range keys {
		// Check if lease is still active
		leaseData, err := s.redis.Client().HGetAll(ctx, key).Result()
		if err != nil {
			continue
		}

		if len(leaseData) == 0 {
			continue
		}

		// Extend lease in Redis
		newExpiresAt := now.Add(s.config.LeaseDuration)
		pipe := s.redis.Client().Pipeline()
		pipe.HSet(ctx, key, "expires_at", newExpiresAt.Unix())
		pipe.Expire(ctx, key, s.config.LeaseDuration+time.Minute)
		_, err = pipe.Exec(ctx)

		if err == nil {
			renewedCount++
		}
	}

	if renewedCount > 0 {
		observability.GetLogger(ctx).Debug("Renewed task leases",
			"count", renewedCount,
			"worker_id", s.workerID,
		)
	}

	return nil
}

// releaseAllLeases releases all active leases for this worker
func (s *Service) releaseAllLeases(ctx context.Context) error {
	// Find all leases for this worker
	pattern := fmt.Sprintf("lease:%s:*", s.workerID)
	keys, err := s.redis.Client().Keys(ctx, pattern).Result()
	if err != nil {
		return fmt.Errorf("failed to find lease keys: %w", err)
	}

	if len(keys) == 0 {
		return nil
	}

	// Delete lease keys from Redis
	_, err = s.redis.Client().Del(ctx, keys...).Result()
	if err != nil {
		return fmt.Errorf("failed to delete lease keys: %w", err)
	}

	// Reset tasks back to pending in database
	query := `
		UPDATE delivery_tasks 
		SET status = 'pending', updated_at = $1
		WHERE status = 'processing'
	`

	_, err = s.db.Pool().Exec(ctx, query, time.Now())
	if err != nil {
		return fmt.Errorf("failed to reset processing tasks: %w", err)
	}

	observability.GetLogger(ctx).Info("Released all task leases",
		"worker_id", s.workerID,
		"lease_count", len(keys),
	)

	return nil
}
