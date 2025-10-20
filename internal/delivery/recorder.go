package delivery

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
)

// DeliveryRecorder handles recording of delivery attempts and outcomes
type DeliveryRecorder struct {
	db     *pg.DB
	config *RecorderConfig
}

// RecorderConfig contains recorder configuration
type RecorderConfig struct {
	MaxResponseSize int           `json:"max_response_size"`
	RecordSuccesses bool          `json:"record_successes"`
	RecordFailures  bool          `json:"record_failures"`
	RecordRetries   bool          `json:"record_retries"`
	BatchSize       int           `json:"batch_size"`
	FlushInterval   time.Duration `json:"flush_interval"`
}

// DefaultRecorderConfig returns default recorder configuration
func DefaultRecorderConfig() *RecorderConfig {
	return &RecorderConfig{
		MaxResponseSize: 2048, // 2KB max response snippet
		RecordSuccesses: true,
		RecordFailures:  true,
		RecordRetries:   true,
		BatchSize:       100,
		FlushInterval:   5 * time.Second,
	}
}

// NewDeliveryRecorder creates a new delivery recorder
func NewDeliveryRecorder(db *pg.DB, config *RecorderConfig) *DeliveryRecorder {
	if config == nil {
		config = DefaultRecorderConfig()
	}

	return &DeliveryRecorder{
		db:     db,
		config: config,
	}
}

// RecordDeliveryAttempt records a delivery attempt with its outcome
func (dr *DeliveryRecorder) RecordDeliveryAttempt(ctx context.Context, attempt *DeliveryAttempt) error {
	logger := observability.GetLogger(ctx)

	// Skip recording based on configuration
	if !dr.shouldRecord(attempt) {
		return nil
	}

	// Truncate response if too large
	responseSnippet := dr.truncateResponse(attempt.ResponseBody)

	query := `
		INSERT INTO delivery_attempts (
			event_id, tenant_id, subscription_id, endpoint_id, attempt_no,
			status, http_code, latency_ms, response_snippet, error_kind,
			headers, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`

	// Serialize headers to JSON if present
	var headersJSON []byte
	var err error
	if attempt.ResponseHeaders != nil && len(attempt.ResponseHeaders) > 0 {
		headersJSON, err = json.Marshal(attempt.ResponseHeaders)
		if err != nil {
			logger.Error("Failed to marshal response headers", "error", err)
			headersJSON = nil
		}
	}

	_, err = dr.db.Pool().Exec(ctx, query,
		attempt.EventID,
		attempt.TenantID,
		attempt.SubscriptionID,
		attempt.EndpointID,
		attempt.AttemptNo,
		attempt.Status,
		attempt.HTTPCode,
		attempt.LatencyMs,
		responseSnippet,
		attempt.ErrorKind,
		headersJSON,
		attempt.CreatedAt,
	)

	if err != nil {
		return fmt.Errorf("failed to record delivery attempt: %w", err)
	}

	logger.Debug("Recorded delivery attempt",
		"event_id", attempt.EventID,
		"attempt_no", attempt.AttemptNo,
		"status", attempt.Status,
		"http_code", attempt.HTTPCode,
		"latency_ms", attempt.LatencyMs,
	)

	return nil
}

// RecordSuccessfulDelivery records a successful webhook delivery
func (dr *DeliveryRecorder) RecordSuccessfulDelivery(ctx context.Context, req *DeliveryRequest, result *DeliveryResult) error {
	attempt := &DeliveryAttempt{
		EventID:         req.Event.ID,
		TenantID:        req.Event.TenantID,
		SubscriptionID:  req.Subscription.ID,
		EndpointID:      req.Endpoint.ID,
		AttemptNo:       req.AttemptNo,
		Status:          "success",
		HTTPCode:        result.StatusCode,
		LatencyMs:       int(result.Duration.Milliseconds()),
		ResponseBody:    result.ResponseBody,
		ResponseHeaders: result.Headers,
		ErrorKind:       "",
		CreatedAt:       time.Now(),
	}

	return dr.RecordDeliveryAttempt(ctx, attempt)
}

// RecordFailedDelivery records a failed webhook delivery
func (dr *DeliveryRecorder) RecordFailedDelivery(ctx context.Context, req *DeliveryRequest, result *DeliveryResult) error {
	attempt := &DeliveryAttempt{
		EventID:         req.Event.ID,
		TenantID:        req.Event.TenantID,
		SubscriptionID:  req.Subscription.ID,
		EndpointID:      req.Endpoint.ID,
		AttemptNo:       req.AttemptNo,
		Status:          "fail",
		HTTPCode:        result.StatusCode,
		LatencyMs:       int(result.Duration.Milliseconds()),
		ResponseBody:    result.ResponseBody,
		ResponseHeaders: result.Headers,
		ErrorKind:       result.ErrorType,
		CreatedAt:       time.Now(),
	}

	return dr.RecordDeliveryAttempt(ctx, attempt)
}

// GetDeliveryHistory returns delivery attempts for an event
func (dr *DeliveryRecorder) GetDeliveryHistory(ctx context.Context, eventID string, limit int) ([]*DeliveryAttempt, error) {
	if limit <= 0 {
		limit = 50 // Default limit
	}

	query := `
		SELECT event_id, tenant_id, subscription_id, endpoint_id, attempt_no,
		       status, http_code, latency_ms, response_snippet, error_kind,
		       headers, created_at
		FROM delivery_attempts
		WHERE event_id = $1
		ORDER BY attempt_no ASC, created_at ASC
		LIMIT $2
	`

	rows, err := dr.db.Pool().Query(ctx, query, eventID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query delivery history: %w", err)
	}
	defer rows.Close()

	var attempts []*DeliveryAttempt

	for rows.Next() {
		attempt := &DeliveryAttempt{}
		var headersJSON []byte

		err := rows.Scan(
			&attempt.EventID,
			&attempt.TenantID,
			&attempt.SubscriptionID,
			&attempt.EndpointID,
			&attempt.AttemptNo,
			&attempt.Status,
			&attempt.HTTPCode,
			&attempt.LatencyMs,
			&attempt.ResponseBody,
			&attempt.ErrorKind,
			&headersJSON,
			&attempt.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan delivery attempt: %w", err)
		}

		// Deserialize headers if present
		if headersJSON != nil {
			if err := json.Unmarshal(headersJSON, &attempt.ResponseHeaders); err != nil {
				// Log error but continue
				logger := observability.GetLogger(ctx)
				logger.Error("Failed to unmarshal response headers", "error", err)
			}
		}

		attempts = append(attempts, attempt)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating delivery attempts: %w", err)
	}

	return attempts, nil
}

// GetEndpointDeliveryStats returns delivery statistics for an endpoint
func (dr *DeliveryRecorder) GetEndpointDeliveryStats(ctx context.Context, endpointID string, since time.Time) (*EndpointStats, error) {
	query := `
		SELECT 
			COUNT(*) as total_attempts,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms,
			MIN(latency_ms) as min_latency_ms,
			MAX(latency_ms) as max_latency_ms,
			COUNT(DISTINCT error_kind) FILTER (WHERE error_kind != '') as unique_error_types
		FROM delivery_attempts
		WHERE endpoint_id = $1 AND created_at >= $2
	`

	stats := &EndpointStats{EndpointID: endpointID}

	err := dr.db.Pool().QueryRow(ctx, query, endpointID, since).Scan(
		&stats.TotalAttempts,
		&stats.SuccessfulAttempts,
		&stats.FailedAttempts,
		&stats.AvgLatencyMs,
		&stats.MinLatencyMs,
		&stats.MaxLatencyMs,
		&stats.UniqueErrorTypes,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to get endpoint delivery stats: %w", err)
	}

	// Calculate derived metrics
	if stats.TotalAttempts > 0 {
		stats.SuccessRate = float64(stats.SuccessfulAttempts) / float64(stats.TotalAttempts) * 100
		stats.FailureRate = float64(stats.FailedAttempts) / float64(stats.TotalAttempts) * 100
	}

	return stats, nil
}

// GetTopErrors returns the most common error types for an endpoint
func (dr *DeliveryRecorder) GetTopErrors(ctx context.Context, endpointID string, since time.Time, limit int) (map[string]*ErrorStats, error) {
	if limit <= 0 {
		limit = 10
	}

	query := `
		SELECT error_kind, 
		       COUNT(*) as count,
		       MAX(created_at) as last_seen,
		       AVG(latency_ms) as avg_latency_ms
		FROM delivery_attempts
		WHERE endpoint_id = $1 AND created_at >= $2 AND status = 'fail' AND error_kind != ''
		GROUP BY error_kind
		ORDER BY count DESC, last_seen DESC
		LIMIT $3
	`

	rows, err := dr.db.Pool().Query(ctx, query, endpointID, since, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query top errors: %w", err)
	}
	defer rows.Close()

	errors := make(map[string]*ErrorStats)

	for rows.Next() {
		var errorKind string
		var count int64
		var lastSeen time.Time
		var avgLatency float64

		err := rows.Scan(&errorKind, &count, &lastSeen, &avgLatency)
		if err != nil {
			return nil, fmt.Errorf("failed to scan error stats: %w", err)
		}

		errors[errorKind] = &ErrorStats{
			ErrorKind:    errorKind,
			Count:        count,
			LastSeen:     lastSeen,
			AvgLatencyMs: avgLatency,
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating error stats: %w", err)
	}

	return errors, nil
}

// GetRecentFailures returns recent delivery failures for debugging
func (dr *DeliveryRecorder) GetRecentFailures(ctx context.Context, tenantID string, limit int) ([]*DeliveryAttempt, error) {
	if limit <= 0 {
		limit = 50
	}

	query := `
		SELECT da.event_id, da.tenant_id, da.subscription_id, da.endpoint_id, da.attempt_no,
		       da.status, da.http_code, da.latency_ms, da.response_snippet, da.error_kind,
		       da.headers, da.created_at
		FROM delivery_attempts da
		WHERE da.tenant_id = $1 AND da.status = 'fail'
		ORDER BY da.created_at DESC
		LIMIT $2
	`

	rows, err := dr.db.Pool().Query(ctx, query, tenantID, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to query recent failures: %w", err)
	}
	defer rows.Close()

	var failures []*DeliveryAttempt

	for rows.Next() {
		attempt := &DeliveryAttempt{}
		var headersJSON []byte

		err := rows.Scan(
			&attempt.EventID,
			&attempt.TenantID,
			&attempt.SubscriptionID,
			&attempt.EndpointID,
			&attempt.AttemptNo,
			&attempt.Status,
			&attempt.HTTPCode,
			&attempt.LatencyMs,
			&attempt.ResponseBody,
			&attempt.ErrorKind,
			&headersJSON,
			&attempt.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan failure attempt: %w", err)
		}

		// Deserialize headers if present
		if headersJSON != nil {
			if err := json.Unmarshal(headersJSON, &attempt.ResponseHeaders); err != nil {
				logger := observability.GetLogger(ctx)
				logger.Error("Failed to unmarshal response headers", "error", err)
			}
		}

		failures = append(failures, attempt)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating recent failures: %w", err)
	}

	return failures, nil
}

// DeleteOldAttempts deletes delivery attempts older than the specified duration
func (dr *DeliveryRecorder) DeleteOldAttempts(ctx context.Context, olderThan time.Duration) (int64, error) {
	cutoff := time.Now().Add(-olderThan)

	query := `DELETE FROM delivery_attempts WHERE created_at < $1`

	result, err := dr.db.Pool().Exec(ctx, query, cutoff)
	if err != nil {
		return 0, fmt.Errorf("failed to delete old delivery attempts: %w", err)
	}

	deleted := result.RowsAffected()

	logger := observability.GetLogger(ctx)
	logger.Info("Deleted old delivery attempts",
		"deleted_count", deleted,
		"cutoff", cutoff)

	return deleted, nil
}

// shouldRecord determines if an attempt should be recorded based on configuration
func (dr *DeliveryRecorder) shouldRecord(attempt *DeliveryAttempt) bool {
	switch attempt.Status {
	case "success":
		return dr.config.RecordSuccesses
	case "fail":
		return dr.config.RecordFailures
	case "retry":
		return dr.config.RecordRetries
	default:
		return true // Record unknown statuses by default
	}
}

// truncateResponse truncates response body to configured maximum size
func (dr *DeliveryRecorder) truncateResponse(response string) string {
	if len(response) <= dr.config.MaxResponseSize {
		return response
	}

	truncated := response[:dr.config.MaxResponseSize-3] + "..."
	return truncated
}

// DeliveryAttempt represents a delivery attempt record
type DeliveryAttempt struct {
	EventID         string              `json:"event_id" db:"event_id"`
	TenantID        string              `json:"tenant_id" db:"tenant_id"`
	SubscriptionID  string              `json:"subscription_id" db:"subscription_id"`
	EndpointID      string              `json:"endpoint_id" db:"endpoint_id"`
	AttemptNo       int                 `json:"attempt_no" db:"attempt_no"`
	Status          string              `json:"status" db:"status"` // success, fail, retry
	HTTPCode        int                 `json:"http_code" db:"http_code"`
	LatencyMs       int                 `json:"latency_ms" db:"latency_ms"`
	ResponseBody    string              `json:"response_body,omitempty" db:"response_snippet"`
	ResponseHeaders map[string][]string `json:"response_headers,omitempty" db:"headers"`
	ErrorKind       string              `json:"error_kind,omitempty" db:"error_kind"`
	CreatedAt       time.Time           `json:"created_at" db:"created_at"`
}

// EndpointStats represents delivery statistics for an endpoint
type EndpointStats struct {
	EndpointID         string  `json:"endpoint_id"`
	TotalAttempts      int64   `json:"total_attempts"`
	SuccessfulAttempts int64   `json:"successful_attempts"`
	FailedAttempts     int64   `json:"failed_attempts"`
	SuccessRate        float64 `json:"success_rate"`
	FailureRate        float64 `json:"failure_rate"`
	AvgLatencyMs       float64 `json:"avg_latency_ms"`
	MinLatencyMs       int     `json:"min_latency_ms"`
	MaxLatencyMs       int     `json:"max_latency_ms"`
	UniqueErrorTypes   int     `json:"unique_error_types"`
}

// ErrorStats represents statistics for a specific error type
type ErrorStats struct {
	ErrorKind    string    `json:"error_kind"`
	Count        int64     `json:"count"`
	LastSeen     time.Time `json:"last_seen"`
	AvgLatencyMs float64   `json:"avg_latency_ms"`
}
