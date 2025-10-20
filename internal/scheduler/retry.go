package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
)

// RetryPolicy defines how tasks should be retried
type RetryPolicy struct {
	MaxAttempts       int           `json:"max_attempts"`
	InitialDelay      time.Duration `json:"initial_delay"`
	MaxDelay          time.Duration `json:"max_delay"`
	BackoffMultiplier float64       `json:"backoff_multiplier"`
	JitterFactor      float64       `json:"jitter_factor"`

	// Custom delays for specific attempt numbers
	CustomDelays map[int]time.Duration `json:"custom_delays,omitempty"`
}

// DefaultRetryPolicy returns a sensible default retry policy
func DefaultRetryPolicy() *RetryPolicy {
	return &RetryPolicy{
		MaxAttempts:       5,
		InitialDelay:      30 * time.Second,
		MaxDelay:          30 * time.Minute,
		BackoffMultiplier: 2.0,
		JitterFactor:      0.1,
	}
}

// AggressiveRetryPolicy for critical events
func AggressiveRetryPolicy() *RetryPolicy {
	return &RetryPolicy{
		MaxAttempts:       10,
		InitialDelay:      5 * time.Second,
		MaxDelay:          5 * time.Minute,
		BackoffMultiplier: 1.5,
		JitterFactor:      0.2,
	}
}

// ConservativeRetryPolicy for less critical events
func ConservativeRetryPolicy() *RetryPolicy {
	return &RetryPolicy{
		MaxAttempts:       3,
		InitialDelay:      2 * time.Minute,
		MaxDelay:          1 * time.Hour,
		BackoffMultiplier: 3.0,
		JitterFactor:      0.05,
	}
}

// CalculateNextDelay calculates the delay for the next retry attempt
func (rp *RetryPolicy) CalculateNextDelay(attempt int) time.Duration {
	if attempt <= 0 {
		return rp.InitialDelay
	}

	// Check for custom delay first
	if rp.CustomDelays != nil {
		if customDelay, exists := rp.CustomDelays[attempt]; exists {
			return rp.applyJitter(customDelay)
		}
	}

	// Calculate exponential backoff: delay = initial * multiplier^(attempt-1)
	delay := float64(rp.InitialDelay) * math.Pow(rp.BackoffMultiplier, float64(attempt-1))

	// Apply maximum delay cap
	if delay > float64(rp.MaxDelay) {
		delay = float64(rp.MaxDelay)
	}

	// Ensure minimum delay
	if delay < float64(rp.InitialDelay) {
		delay = float64(rp.InitialDelay)
	}

	return rp.applyJitter(time.Duration(delay))
}

// applyJitter adds random jitter to prevent thundering herd effects
func (rp *RetryPolicy) applyJitter(delay time.Duration) time.Duration {
	if rp.JitterFactor <= 0 {
		return delay
	}

	// Add random jitter: [-jitterFactor, +jitterFactor] * delay
	jitter := float64(delay) * rp.JitterFactor * (rand.Float64()*2 - 1)
	finalDelay := delay + time.Duration(jitter)

	// Ensure we don't go below a reasonable minimum
	if finalDelay < time.Second {
		return time.Second
	}

	return finalDelay
}

// ShouldRetry determines if a task should be retried based on attempt count
func (rp *RetryPolicy) ShouldRetry(attempt int) bool {
	return attempt < rp.MaxAttempts
}

// RetryManager handles retry scheduling for different types of failures
type RetryManager struct {
	db                *pg.DB
	defaultPolicy     *RetryPolicy
	endpointPolicies  map[string]*RetryPolicy
	eventTypePolicies map[string]*RetryPolicy
}

// NewRetryManager creates a new retry manager
func NewRetryManager(db *pg.DB) *RetryManager {
	return &RetryManager{
		db:                db,
		defaultPolicy:     DefaultRetryPolicy(),
		endpointPolicies:  make(map[string]*RetryPolicy),
		eventTypePolicies: make(map[string]*RetryPolicy),
	}
}

// SetEndpointPolicy sets a custom retry policy for an endpoint
func (rm *RetryManager) SetEndpointPolicy(endpointID string, policy *RetryPolicy) {
	rm.endpointPolicies[endpointID] = policy
}

// SetEventTypePolicy sets a custom retry policy for an event type
func (rm *RetryManager) SetEventTypePolicy(eventType string, policy *RetryPolicy) {
	rm.eventTypePolicies[eventType] = policy
}

// GetRetryPolicy returns the appropriate retry policy for a task
func (rm *RetryManager) GetRetryPolicy(task *DeliveryTask) *RetryPolicy {
	// Check for endpoint-specific policy first
	if policy, exists := rm.endpointPolicies[task.EndpointID]; exists {
		return policy
	}

	// Check for event type-specific policy
	if task.Event != nil {
		if policy, exists := rm.eventTypePolicies[task.Event.Type]; exists {
			return policy
		}
	}

	// Return default policy
	return rm.defaultPolicy
}

// ScheduleRetry schedules a failed task for retry
func (rm *RetryManager) ScheduleRetry(ctx context.Context, task *DeliveryTask, errorType string, errorMsg string) error {
	logger := observability.GetLogger(ctx)

	policy := rm.GetRetryPolicy(task)
	nextAttempt := task.Attempt + 1

	// Check if we should retry
	if !policy.ShouldRetry(nextAttempt) {
		return rm.moveToDLQ(ctx, task, "max_retries_exceeded", errorMsg)
	}

	// Calculate next retry delay
	delay := policy.CalculateNextDelay(nextAttempt)
	scheduledFor := time.Now().Add(delay)

	// Begin transaction
	tx, err := rm.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Update task for retry
	updateQuery := `
		UPDATE delivery_tasks 
		SET attempt = $1, status = 'pending', scheduled_for = $2, updated_at = $3
		WHERE id = $4
	`

	now := time.Now()
	_, err = tx.Exec(ctx, updateQuery, nextAttempt, scheduledFor, now, task.ID)
	if err != nil {
		return fmt.Errorf("failed to update task for retry: %w", err)
	}

	// Record the failed attempt
	err = rm.recordDeliveryAttempt(ctx, tx, task, "fail", errorType, errorMsg, 0, 0)
	if err != nil {
		logger.Error("Failed to record delivery attempt", "error", err)
		// Don't fail the retry for this
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit retry: %w", err)
	}

	logger.Info("Task scheduled for retry",
		"task_id", task.ID,
		"attempt", nextAttempt,
		"delay", delay,
		"scheduled_for", scheduledFor,
		"error_type", errorType,
	)

	return nil
}

// moveToDLQ moves a task to the dead letter queue
func (rm *RetryManager) moveToDLQ(ctx context.Context, task *DeliveryTask, reason, errorDetail string) error {
	logger := observability.GetLogger(ctx)

	// Begin transaction
	tx, err := rm.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Update task status to failed
	updateQuery := `
		UPDATE delivery_tasks 
		SET status = 'failed', updated_at = $1
		WHERE id = $2
	`

	now := time.Now()
	_, err = tx.Exec(ctx, updateQuery, now, task.ID)
	if err != nil {
		return fmt.Errorf("failed to update task status: %w", err)
	}

	// Insert into DLQ
	dlqQuery := `
		INSERT INTO dlq_items (tenant_id, event_id, subscription_id, endpoint_id, reason, error_detail, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err = tx.Exec(ctx, dlqQuery,
		task.TenantID, task.EventID, task.SubscriptionID, task.EndpointID,
		reason, errorDetail, now)
	if err != nil {
		return fmt.Errorf("failed to insert DLQ item: %w", err)
	}

	// Record the final failed attempt
	err = rm.recordDeliveryAttempt(ctx, tx, task, "fail", reason, errorDetail, 0, 0)
	if err != nil {
		logger.Error("Failed to record final delivery attempt", "error", err)
		// Don't fail the DLQ insertion for this
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit DLQ insertion: %w", err)
	}

	logger.Warn("Task moved to DLQ",
		"task_id", task.ID,
		"reason", reason,
		"attempt", task.Attempt,
	)

	return nil
}

// recordDeliveryAttempt records a delivery attempt in the database
func (rm *RetryManager) recordDeliveryAttempt(ctx context.Context, tx pg.Tx, task *DeliveryTask,
	status, errorKind, errorDetail string, httpCode int, latencyMs int) error {

	var responseSnippet *string
	if errorDetail != "" && len(errorDetail) > 1000 {
		truncated := errorDetail[:1000] + "..."
		responseSnippet = &truncated
	} else if errorDetail != "" {
		responseSnippet = &errorDetail
	}

	query := `
		INSERT INTO delivery_attempts (
			event_id, tenant_id, subscription_id, endpoint_id, attempt_no,
			status, http_code, latency_ms, response_snippet, error_kind, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`

	_, err := tx.Exec(ctx, query,
		task.EventID, task.TenantID, task.SubscriptionID, task.EndpointID, task.Attempt+1,
		status, httpCode, latencyMs, responseSnippet, errorKind, time.Now())

	return err
}

// RetryAnalyzer provides insights into retry patterns
type RetryAnalyzer struct {
	db *pg.DB
}

// NewRetryAnalyzer creates a new retry analyzer
func NewRetryAnalyzer(db *pg.DB) *RetryAnalyzer {
	return &RetryAnalyzer{db: db}
}

// RetryStats represents retry statistics
type RetryStats struct {
	TotalTasks      int64   `json:"total_tasks"`
	SuccessfulTasks int64   `json:"successful_tasks"`
	FailedTasks     int64   `json:"failed_tasks"`
	RetryRate       float64 `json:"retry_rate"`
	AvgAttempts     float64 `json:"avg_attempts"`
	DLQItems        int64   `json:"dlq_items"`
}

// GetRetryStats returns retry statistics for a tenant and time period
func (ra *RetryAnalyzer) GetRetryStats(ctx context.Context, tenantID string, since, until time.Time) (*RetryStats, error) {
	query := `
		WITH task_stats AS (
			SELECT 
				COUNT(*) as total_tasks,
				COUNT(CASE WHEN status = 'completed' THEN 1 END) as successful_tasks,
				COUNT(CASE WHEN status = 'failed' THEN 1 END) as failed_tasks,
				AVG(attempt + 1) as avg_attempts
			FROM delivery_tasks 
			WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3
		),
		dlq_stats AS (
			SELECT COUNT(*) as dlq_items
			FROM dlq_items
			WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3
		)
		SELECT 
			ts.total_tasks, ts.successful_tasks, ts.failed_tasks, ts.avg_attempts,
			ds.dlq_items
		FROM task_stats ts, dlq_stats ds
	`

	var stats RetryStats
	err := ra.db.Pool().QueryRow(ctx, query, tenantID, since, until).Scan(
		&stats.TotalTasks, &stats.SuccessfulTasks, &stats.FailedTasks, &stats.AvgAttempts,
		&stats.DLQItems,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get retry stats: %w", err)
	}

	// Calculate retry rate
	if stats.TotalTasks > 0 {
		retriedTasks := stats.TotalTasks - stats.SuccessfulTasks - stats.FailedTasks
		stats.RetryRate = float64(retriedTasks) / float64(stats.TotalTasks) * 100
	}

	return &stats, nil
}

// GetEndpointRetryStats returns retry statistics per endpoint
func (ra *RetryAnalyzer) GetEndpointRetryStats(ctx context.Context, tenantID string, since, until time.Time) (map[string]*RetryStats, error) {
	query := `
		SELECT 
			endpoint_id,
			COUNT(*) as total_attempts,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms
		FROM delivery_attempts 
		WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3
		GROUP BY endpoint_id
	`

	rows, err := ra.db.Pool().Query(ctx, query, tenantID, since, until)
	if err != nil {
		return nil, fmt.Errorf("failed to query endpoint stats: %w", err)
	}
	defer rows.Close()

	stats := make(map[string]*RetryStats)

	for rows.Next() {
		var endpointID string
		var totalAttempts, successfulAttempts, failedAttempts int64
		var avgLatency float64

		err := rows.Scan(&endpointID, &totalAttempts, &successfulAttempts, &failedAttempts, &avgLatency)
		if err != nil {
			return nil, fmt.Errorf("failed to scan endpoint stats: %w", err)
		}

		endpointStats := &RetryStats{
			TotalTasks:      totalAttempts,
			SuccessfulTasks: successfulAttempts,
			FailedTasks:     failedAttempts,
		}

		if totalAttempts > 0 {
			endpointStats.RetryRate = float64(failedAttempts) / float64(totalAttempts) * 100
		}

		stats[endpointID] = endpointStats
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating endpoint stats: %w", err)
	}

	return stats, nil
}

// GetFailureReasons returns the most common failure reasons
func (ra *RetryAnalyzer) GetFailureReasons(ctx context.Context, tenantID string, since, until time.Time, limit int) (map[string]int64, error) {
	query := `
		SELECT error_kind, COUNT(*) as count
		FROM delivery_attempts 
		WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3 AND status = 'fail'
		GROUP BY error_kind
		ORDER BY count DESC
		LIMIT $4
	`

	rows, err := ra.db.Pool().Query(ctx, query, tenantID, since, until, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query failure reasons: %w", err)
	}
	defer rows.Close()

	reasons := make(map[string]int64)

	for rows.Next() {
		var errorKind string
		var count int64

		err := rows.Scan(&errorKind, &count)
		if err != nil {
			return nil, fmt.Errorf("failed to scan failure reason: %w", err)
		}

		reasons[errorKind] = count
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating failure reasons: %w", err)
	}

	return reasons, nil
}

// Configuration helpers for storing/loading retry policies from database

// SaveRetryPolicyToEndpoint stores a retry policy in the endpoint's configuration
func SaveRetryPolicyToEndpoint(ctx context.Context, db *pg.DB, endpointID string, policy *RetryPolicy) error {
	policyJSON, err := json.Marshal(policy)
	if err != nil {
		return fmt.Errorf("failed to marshal retry policy: %w", err)
	}

	query := `
		UPDATE endpoints 
		SET backoff = jsonb_set(COALESCE(backoff, '{}'::jsonb), '{retry_policy}', $1::jsonb)
		WHERE id = $2
	`

	_, err = db.Pool().Exec(ctx, query, string(policyJSON), endpointID)
	if err != nil {
		return fmt.Errorf("failed to save retry policy to endpoint: %w", err)
	}

	return nil
}

// LoadRetryPolicyFromEndpoint loads a retry policy from the endpoint's configuration
func LoadRetryPolicyFromEndpoint(ctx context.Context, db *pg.DB, endpointID string) (*RetryPolicy, error) {
	query := `
		SELECT backoff->'retry_policy' 
		FROM endpoints 
		WHERE id = $1 AND backoff ? 'retry_policy'
	`

	var policyJSON string
	err := db.Pool().QueryRow(ctx, query, endpointID).Scan(&policyJSON)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return DefaultRetryPolicy(), nil // Return default if no custom policy
		}
		return nil, fmt.Errorf("failed to load retry policy from endpoint: %w", err)
	}

	var policy RetryPolicy
	if err := json.Unmarshal([]byte(policyJSON), &policy); err != nil {
		return nil, fmt.Errorf("failed to unmarshal retry policy: %w", err)
	}

	return &policy, nil
}
