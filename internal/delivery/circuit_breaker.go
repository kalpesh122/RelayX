package delivery

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
)

// CircuitState represents the state of a circuit breaker
type CircuitState string

const (
	CircuitStateClosed   CircuitState = "closed"    // Normal operation
	CircuitStateOpen     CircuitState = "open"      // Failing fast
	CircuitStateHalfOpen CircuitState = "half_open" // Testing recovery
)

// CircuitBreaker manages circuit breaker state for individual endpoints
type CircuitBreaker struct {
	db     *pg.DB
	config *CircuitBreakerConfig

	// In-memory cache to avoid database hits on every request
	cache   map[string]*CircuitBreakerState
	cacheMu sync.RWMutex

	// Background cleanup
	stopCh chan struct{}
}

// CircuitBreakerConfig contains circuit breaker configuration
type CircuitBreakerConfig struct {
	FailureThreshold     int           `json:"failure_threshold"`
	RecoveryThreshold    int           `json:"recovery_threshold"`
	Timeout              time.Duration `json:"timeout"`
	MaxHalfOpenRequests  int           `json:"max_half_open_requests"`
	CacheRefreshInterval time.Duration `json:"cache_refresh_interval"`
	CacheExpiry          time.Duration `json:"cache_expiry"`
}

// DefaultCircuitBreakerConfig returns default configuration
func DefaultCircuitBreakerConfig() *CircuitBreakerConfig {
	return &CircuitBreakerConfig{
		FailureThreshold:     10,
		RecoveryThreshold:    5,
		Timeout:              60 * time.Second,
		MaxHalfOpenRequests:  3,
		CacheRefreshInterval: 30 * time.Second,
		CacheExpiry:          5 * time.Minute,
	}
}

// CircuitBreakerState represents the current state of a circuit breaker
type CircuitBreakerState struct {
	EndpointID    string       `json:"endpoint_id" db:"endpoint_id"`
	State         CircuitState `json:"state" db:"state"`
	FailureCount  int          `json:"failure_count" db:"failure_count"`
	LastFailureAt *time.Time   `json:"last_failure_at,omitempty" db:"last_failure_at"`
	LastSuccessAt *time.Time   `json:"last_success_at,omitempty" db:"last_success_at"`
	NextAttemptAt *time.Time   `json:"next_attempt_at,omitempty" db:"next_attempt_at"`
	UpdatedAt     time.Time    `json:"updated_at" db:"updated_at"`

	// Runtime tracking for half-open state
	halfOpenRequests int       `json:"-"`
	cacheExpiresAt   time.Time `json:"-"`
}

// NewCircuitBreaker creates a new circuit breaker manager
func NewCircuitBreaker(db *pg.DB, config *CircuitBreakerConfig) *CircuitBreaker {
	if config == nil {
		config = DefaultCircuitBreakerConfig()
	}

	cb := &CircuitBreaker{
		db:     db,
		config: config,
		cache:  make(map[string]*CircuitBreakerState),
		stopCh: make(chan struct{}),
	}

	// Start background cache refresh
	go cb.cacheRefreshLoop()

	return cb
}

// CanExecute checks if a request can be executed for the given endpoint
func (cb *CircuitBreaker) CanExecute(ctx context.Context, endpointID string) (bool, error) {
	state, err := cb.getState(ctx, endpointID)
	if err != nil {
		// If we can't get circuit breaker state, allow execution but log error
		observability.GetLogger(ctx).Error("Failed to get circuit breaker state",
			"endpoint_id", endpointID, "error", err)
		return true, nil
	}

	now := time.Now()

	switch state.State {
	case CircuitStateClosed:
		return true, nil

	case CircuitStateOpen:
		// Check if timeout period has elapsed
		if state.NextAttemptAt != nil && now.After(*state.NextAttemptAt) {
			// Transition to half-open
			if err := cb.transitionToHalfOpen(ctx, endpointID); err != nil {
				observability.GetLogger(ctx).Error("Failed to transition to half-open",
					"endpoint_id", endpointID, "error", err)
			}
			return true, nil
		}
		return false, fmt.Errorf("circuit breaker is open")

	case CircuitStateHalfOpen:
		// Allow limited requests in half-open state
		if state.halfOpenRequests < cb.config.MaxHalfOpenRequests {
			state.halfOpenRequests++
			return true, nil
		}
		return false, fmt.Errorf("circuit breaker is half-open with max requests reached")

	default:
		return true, nil
	}
}

// RecordSuccess records a successful request
func (cb *CircuitBreaker) RecordSuccess(ctx context.Context, endpointID string) error {
	logger := observability.GetLogger(ctx)

	// Begin transaction
	tx, err := cb.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Get current state
	currentState, err := cb.getStateFromDB(ctx, tx, endpointID)
	if err != nil && err.Error() != "no rows in result set" {
		return fmt.Errorf("failed to get current state: %w", err)
	}

	now := time.Now()

	if currentState == nil {
		// Create new state entry for success
		query := `
			INSERT INTO circuit_breaker_state (endpoint_id, state, failure_count, last_success_at, updated_at)
			VALUES ($1, $2, $3, $4, $5)
		`
		_, err = tx.Exec(ctx, query, endpointID, CircuitStateClosed, 0, now, now)
		if err != nil {
			return fmt.Errorf("failed to insert circuit breaker state: %w", err)
		}
	} else {
		// Update existing state
		newState := CircuitStateClosed
		newFailureCount := 0

		// In half-open state, check if we have enough successes to close
		if currentState.State == CircuitStateHalfOpen {
			// For simplicity, any success in half-open closes the circuit
			// In production, you might want to require multiple consecutive successes
			logger.Info("Circuit breaker transitioning from half-open to closed",
				"endpoint_id", endpointID)
		}

		query := `
			UPDATE circuit_breaker_state 
			SET state = $2, failure_count = $3, last_success_at = $4, updated_at = $5,
				next_attempt_at = NULL
			WHERE endpoint_id = $1
		`

		_, err = tx.Exec(ctx, query, endpointID, newState, newFailureCount, now, now)
		if err != nil {
			return fmt.Errorf("failed to update circuit breaker state: %w", err)
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit success record: %w", err)
	}

	// Update cache
	cb.cacheMu.Lock()
	if state, exists := cb.cache[endpointID]; exists {
		state.State = CircuitStateClosed
		state.FailureCount = 0
		state.LastSuccessAt = &now
		state.NextAttemptAt = nil
		state.UpdatedAt = now
		state.halfOpenRequests = 0
		state.cacheExpiresAt = now.Add(cb.config.CacheExpiry)
	}
	cb.cacheMu.Unlock()

	logger.Debug("Recorded circuit breaker success", "endpoint_id", endpointID)
	return nil
}

// RecordFailure records a failed request
func (cb *CircuitBreaker) RecordFailure(ctx context.Context, endpointID string, errorType string) error {
	logger := observability.GetLogger(ctx)

	// Begin transaction
	tx, err := cb.db.Pool().Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Get current state
	currentState, err := cb.getStateFromDB(ctx, tx, endpointID)
	if err != nil && err.Error() != "no rows in result set" {
		return fmt.Errorf("failed to get current state: %w", err)
	}

	now := time.Now()
	nextAttemptAt := now.Add(cb.config.Timeout)

	if currentState == nil {
		// Create new state entry for first failure
		query := `
			INSERT INTO circuit_breaker_state (endpoint_id, state, failure_count, last_failure_at, updated_at)
			VALUES ($1, $2, $3, $4, $5)
		`

		newState := CircuitStateClosed
		if cb.config.FailureThreshold <= 1 {
			newState = CircuitStateOpen
		}

		_, err = tx.Exec(ctx, query, endpointID, newState, 1, now, now)
		if err != nil {
			return fmt.Errorf("failed to insert circuit breaker state: %w", err)
		}
	} else {
		// Update existing state
		newFailureCount := currentState.FailureCount + 1
		newState := currentState.State

		// Check if we should transition to open state
		if currentState.State == CircuitStateClosed && newFailureCount >= cb.config.FailureThreshold {
			newState = CircuitStateOpen
			logger.Warn("Circuit breaker opening due to failure threshold",
				"endpoint_id", endpointID,
				"failure_count", newFailureCount,
				"threshold", cb.config.FailureThreshold)
		} else if currentState.State == CircuitStateHalfOpen {
			// Any failure in half-open state should reopen the circuit
			newState = CircuitStateOpen
			logger.Warn("Circuit breaker reopening from half-open state",
				"endpoint_id", endpointID)
		}

		query := `
			UPDATE circuit_breaker_state 
			SET state = $2, failure_count = $3, last_failure_at = $4, updated_at = $5, next_attempt_at = $6
			WHERE endpoint_id = $1
		`

		var nextAttemptPtr *time.Time
		if newState == CircuitStateOpen {
			nextAttemptPtr = &nextAttemptAt
		}

		_, err = tx.Exec(ctx, query, endpointID, newState, newFailureCount, now, now, nextAttemptPtr)
		if err != nil {
			return fmt.Errorf("failed to update circuit breaker state: %w", err)
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit failure record: %w", err)
	}

	// Update cache
	cb.cacheMu.Lock()
	state := cb.cache[endpointID]
	if state == nil {
		state = &CircuitBreakerState{EndpointID: endpointID}
		cb.cache[endpointID] = state
	}

	state.FailureCount++
	state.LastFailureAt = &now
	state.UpdatedAt = now
	state.halfOpenRequests = 0
	state.cacheExpiresAt = now.Add(cb.config.CacheExpiry)

	if state.State == CircuitStateClosed && state.FailureCount >= cb.config.FailureThreshold {
		state.State = CircuitStateOpen
		state.NextAttemptAt = &nextAttemptAt
	} else if state.State == CircuitStateHalfOpen {
		state.State = CircuitStateOpen
		state.NextAttemptAt = &nextAttemptAt
	}
	cb.cacheMu.Unlock()

	logger.Debug("Recorded circuit breaker failure",
		"endpoint_id", endpointID,
		"failure_count", state.FailureCount,
		"state", state.State)

	return nil
}

// GetState returns the current circuit breaker state for an endpoint
func (cb *CircuitBreaker) GetState(ctx context.Context, endpointID string) (*CircuitBreakerState, error) {
	return cb.getState(ctx, endpointID)
}

// getState retrieves circuit breaker state with caching
func (cb *CircuitBreaker) getState(ctx context.Context, endpointID string) (*CircuitBreakerState, error) {
	now := time.Now()

	// Check cache first
	cb.cacheMu.RLock()
	if state, exists := cb.cache[endpointID]; exists && now.Before(state.cacheExpiresAt) {
		cb.cacheMu.RUnlock()
		return state, nil
	}
	cb.cacheMu.RUnlock()

	// Cache miss or expired, fetch from database
	state, err := cb.getStateFromDB(ctx, cb.db.Pool(), endpointID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			// No circuit breaker state exists, return default closed state
			state = &CircuitBreakerState{
				EndpointID:     endpointID,
				State:          CircuitStateClosed,
				FailureCount:   0,
				UpdatedAt:      now,
				cacheExpiresAt: now.Add(cb.config.CacheExpiry),
			}
		} else {
			return nil, fmt.Errorf("failed to get state from database: %w", err)
		}
	} else {
		state.cacheExpiresAt = now.Add(cb.config.CacheExpiry)
	}

	// Update cache
	cb.cacheMu.Lock()
	cb.cache[endpointID] = state
	cb.cacheMu.Unlock()

	return state, nil
}

// getStateFromDB retrieves circuit breaker state from database
func (cb *CircuitBreaker) getStateFromDB(ctx context.Context, querier interface{}, endpointID string) (*CircuitBreakerState, error) {
	query := `
		SELECT endpoint_id, state, failure_count, last_failure_at, last_success_at, next_attempt_at, updated_at
		FROM circuit_breaker_state 
		WHERE endpoint_id = $1
	`

	state := &CircuitBreakerState{}
	var row interface{ Scan(...interface{}) error }

	// Handle both regular DB and transaction
	switch q := querier.(type) {
	case *pg.DB:
		row = q.Pool().QueryRow(ctx, query, endpointID)
	case pg.Tx:
		row = q.QueryRow(ctx, query, endpointID)
	default:
		return nil, fmt.Errorf("unsupported querier type")
	}

	err := row.Scan(
		&state.EndpointID, &state.State, &state.FailureCount,
		&state.LastFailureAt, &state.LastSuccessAt, &state.NextAttemptAt, &state.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}

	return state, nil
}

// transitionToHalfOpen transitions a circuit breaker from open to half-open
func (cb *CircuitBreaker) transitionToHalfOpen(ctx context.Context, endpointID string) error {
	query := `
		UPDATE circuit_breaker_state 
		SET state = $2, updated_at = $3, next_attempt_at = NULL
		WHERE endpoint_id = $1 AND state = $4
	`

	now := time.Now()
	result, err := cb.db.Pool().Exec(ctx, query, endpointID, CircuitStateHalfOpen, now, CircuitStateOpen)
	if err != nil {
		return fmt.Errorf("failed to transition to half-open: %w", err)
	}

	if result.RowsAffected() > 0 {
		// Update cache
		cb.cacheMu.Lock()
		if state, exists := cb.cache[endpointID]; exists {
			state.State = CircuitStateHalfOpen
			state.UpdatedAt = now
			state.NextAttemptAt = nil
			state.halfOpenRequests = 0
			state.cacheExpiresAt = now.Add(cb.config.CacheExpiry)
		}
		cb.cacheMu.Unlock()

		observability.GetLogger(ctx).Info("Circuit breaker transitioned to half-open",
			"endpoint_id", endpointID)
	}

	return nil
}

// cacheRefreshLoop periodically refreshes the cache
func (cb *CircuitBreaker) cacheRefreshLoop() {
	ticker := time.NewTicker(cb.config.CacheRefreshInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			cb.refreshExpiredCache()
		case <-cb.stopCh:
			return
		}
	}
}

// refreshExpiredCache removes expired entries from the cache
func (cb *CircuitBreaker) refreshExpiredCache() {
	now := time.Now()

	cb.cacheMu.Lock()
	defer cb.cacheMu.Unlock()

	for endpointID, state := range cb.cache {
		if now.After(state.cacheExpiresAt) {
			delete(cb.cache, endpointID)
		}
	}
}

// GetAllStates returns circuit breaker states for all endpoints
func (cb *CircuitBreaker) GetAllStates(ctx context.Context, tenantID string) (map[string]*CircuitBreakerState, error) {
	query := `
		SELECT cb.endpoint_id, cb.state, cb.failure_count, cb.last_failure_at, 
		       cb.last_success_at, cb.next_attempt_at, cb.updated_at
		FROM circuit_breaker_state cb
		JOIN endpoints e ON cb.endpoint_id = e.id
		WHERE e.tenant_id = $1
		ORDER BY cb.updated_at DESC
	`

	rows, err := cb.db.Pool().Query(ctx, query, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to query circuit breaker states: %w", err)
	}
	defer rows.Close()

	states := make(map[string]*CircuitBreakerState)

	for rows.Next() {
		state := &CircuitBreakerState{}
		err := rows.Scan(
			&state.EndpointID, &state.State, &state.FailureCount,
			&state.LastFailureAt, &state.LastSuccessAt, &state.NextAttemptAt, &state.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan circuit breaker state: %w", err)
		}

		states[state.EndpointID] = state
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating circuit breaker states: %w", err)
	}

	return states, nil
}

// ResetCircuitBreaker manually resets a circuit breaker to closed state
func (cb *CircuitBreaker) ResetCircuitBreaker(ctx context.Context, endpointID string) error {
	now := time.Now()

	query := `
		UPDATE circuit_breaker_state 
		SET state = $2, failure_count = 0, updated_at = $3, next_attempt_at = NULL
		WHERE endpoint_id = $1
	`

	_, err := cb.db.Pool().Exec(ctx, query, endpointID, CircuitStateClosed, now)
	if err != nil {
		return fmt.Errorf("failed to reset circuit breaker: %w", err)
	}

	// Update cache
	cb.cacheMu.Lock()
	if state, exists := cb.cache[endpointID]; exists {
		state.State = CircuitStateClosed
		state.FailureCount = 0
		state.UpdatedAt = now
		state.NextAttemptAt = nil
		state.halfOpenRequests = 0
		state.cacheExpiresAt = now.Add(cb.config.CacheExpiry)
	}
	cb.cacheMu.Unlock()

	observability.GetLogger(ctx).Info("Circuit breaker manually reset",
		"endpoint_id", endpointID)

	return nil
}

// Close stops the circuit breaker background processes
func (cb *CircuitBreaker) Close() {
	close(cb.stopCh)
}

// GetStats returns circuit breaker statistics
func (cb *CircuitBreaker) GetStats(ctx context.Context) (map[string]interface{}, error) {
	query := `
		SELECT 
			COUNT(*) as total_endpoints,
			COUNT(CASE WHEN state = 'open' THEN 1 END) as open_circuits,
			COUNT(CASE WHEN state = 'half_open' THEN 1 END) as half_open_circuits,
			COUNT(CASE WHEN state = 'closed' THEN 1 END) as closed_circuits,
			AVG(failure_count) as avg_failure_count
		FROM circuit_breaker_state
	`

	var total, open, halfOpen, closed int
	var avgFailures float64

	err := cb.db.Pool().QueryRow(ctx, query).Scan(
		&total, &open, &halfOpen, &closed, &avgFailures)
	if err != nil {
		return nil, fmt.Errorf("failed to get circuit breaker stats: %w", err)
	}

	cb.cacheMu.RLock()
	cacheSize := len(cb.cache)
	cb.cacheMu.RUnlock()

	return map[string]interface{}{
		"total_endpoints":    total,
		"open_circuits":      open,
		"half_open_circuits": halfOpen,
		"closed_circuits":    closed,
		"avg_failure_count":  avgFailures,
		"cache_size":         cacheSize,
		"failure_threshold":  cb.config.FailureThreshold,
		"timeout":            cb.config.Timeout.String(),
	}, nil
}
