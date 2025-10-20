package delivery

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/redis"
)

// ConcurrencyLimiter manages per-endpoint concurrency limits using Redis semaphores
type ConcurrencyLimiter struct {
	redis  *redis.Client
	config *ConcurrencyConfig
}

// ConcurrencyConfig contains concurrency limiting configuration
type ConcurrencyConfig struct {
	DefaultLimit    int           `json:"default_limit"`
	MaxLimit        int           `json:"max_limit"`
	AcquireTimeout  time.Duration `json:"acquire_timeout"`
	SemaphoreExpiry time.Duration `json:"semaphore_expiry"`
	CleanupInterval time.Duration `json:"cleanup_interval"`
}

// DefaultConcurrencyConfig returns default concurrency limiting configuration
func DefaultConcurrencyConfig() *ConcurrencyConfig {
	return &ConcurrencyConfig{
		DefaultLimit:    5,
		MaxLimit:        50,
		AcquireTimeout:  10 * time.Second,
		SemaphoreExpiry: 60 * time.Second,
		CleanupInterval: 30 * time.Second,
	}
}

// NewConcurrencyLimiter creates a new concurrency limiter
func NewConcurrencyLimiter(redisClient *redis.Client, config *ConcurrencyConfig) *ConcurrencyLimiter {
	if config == nil {
		config = DefaultConcurrencyConfig()
	}

	cl := &ConcurrencyLimiter{
		redis:  redisClient,
		config: config,
	}

	// Start background cleanup of expired semaphores
	go cl.cleanupLoop()

	return cl
}

// AcquireSlot attempts to acquire a concurrency slot for an endpoint
func (cl *ConcurrencyLimiter) AcquireSlot(ctx context.Context, endpointID string, limit int) (*ConcurrencySlot, error) {
	logger := observability.GetLogger(ctx)

	// Validate and cap the limit
	if limit <= 0 {
		limit = cl.config.DefaultLimit
	}
	if limit > cl.config.MaxLimit {
		limit = cl.config.MaxLimit
	}

	// Create unique slot ID for this request
	slotID := fmt.Sprintf("%s:%d", endpointID, time.Now().UnixNano())
	semaphoreKey := cl.getSemaphoreKey(endpointID)

	// Use Redis Lua script for atomic semaphore acquisition
	script := `
		local semaphore_key = KEYS[1]
		local slot_id = ARGV[1]
		local limit = tonumber(ARGV[2])
		local expiry = tonumber(ARGV[3])
		local current_time = tonumber(ARGV[4])
		
		-- Clean up expired entries first
		redis.call('ZREMRANGEBYSCORE', semaphore_key, '-inf', current_time - expiry)
		
		-- Check current active count
		local current_count = redis.call('ZCARD', semaphore_key)
		
		if current_count < limit then
			-- Add this slot to the semaphore with current timestamp
			redis.call('ZADD', semaphore_key, current_time, slot_id)
			redis.call('EXPIRE', semaphore_key, expiry)
			return {1, current_count + 1} -- Success, new count
		else
			return {0, current_count} -- Failed, current count
		end
	`

	currentTime := time.Now().Unix()
	result, err := cl.redis.Client().Eval(ctx, script, []string{semaphoreKey},
		slotID, limit, int(cl.config.SemaphoreExpiry.Seconds()), currentTime).Result()

	if err != nil {
		return nil, fmt.Errorf("failed to acquire concurrency slot: %w", err)
	}

	resultSlice, ok := result.([]interface{})
	if !ok || len(resultSlice) != 2 {
		return nil, fmt.Errorf("unexpected Redis script result format")
	}

	acquired, _ := resultSlice[0].(int64)
	currentCount, _ := resultSlice[1].(int64)

	if acquired == 1 {
		logger.Debug("Acquired concurrency slot",
			"endpoint_id", endpointID,
			"slot_id", slotID,
			"current_count", currentCount,
			"limit", limit,
		)

		return &ConcurrencySlot{
			EndpointID: endpointID,
			SlotID:     slotID,
			AcquiredAt: time.Now(),
			limiter:    cl,
		}, nil
	}

	logger.Debug("Failed to acquire concurrency slot - limit reached",
		"endpoint_id", endpointID,
		"current_count", currentCount,
		"limit", limit,
	)

	return nil, fmt.Errorf("concurrency limit reached for endpoint %s: %d/%d", endpointID, currentCount, limit)
}

// TryAcquireSlot attempts to acquire a slot with a timeout
func (cl *ConcurrencyLimiter) TryAcquireSlot(ctx context.Context, endpointID string, limit int) (*ConcurrencySlot, error) {
	// Create context with acquire timeout
	acquireCtx, cancel := context.WithTimeout(ctx, cl.config.AcquireTimeout)
	defer cancel()

	// Retry loop with exponential backoff
	backoff := 10 * time.Millisecond
	maxBackoff := 500 * time.Millisecond

	for {
		slot, err := cl.AcquireSlot(acquireCtx, endpointID, limit)
		if err == nil {
			return slot, nil
		}

		// Check if we should continue retrying
		select {
		case <-acquireCtx.Done():
			return nil, fmt.Errorf("timeout acquiring concurrency slot: %w", acquireCtx.Err())
		case <-time.After(backoff):
			// Exponential backoff
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

// ReleaseSlot releases a concurrency slot
func (cl *ConcurrencyLimiter) ReleaseSlot(ctx context.Context, slot *ConcurrencySlot) error {
	if slot == nil {
		return nil
	}

	semaphoreKey := cl.getSemaphoreKey(slot.EndpointID)

	// Remove the slot from Redis semaphore
	removed, err := cl.redis.Client().ZRem(ctx, semaphoreKey, slot.SlotID).Result()
	if err != nil {
		return fmt.Errorf("failed to release concurrency slot: %w", err)
	}

	if removed > 0 {
		logger := observability.GetLogger(ctx)
		logger.Debug("Released concurrency slot",
			"endpoint_id", slot.EndpointID,
			"slot_id", slot.SlotID,
			"held_duration", time.Since(slot.AcquiredAt),
		)
	}

	return nil
}

// GetCurrentCount returns the current active slot count for an endpoint
func (cl *ConcurrencyLimiter) GetCurrentCount(ctx context.Context, endpointID string) (int, error) {
	semaphoreKey := cl.getSemaphoreKey(endpointID)

	// Clean up expired entries first
	currentTime := time.Now().Unix()
	expiredBefore := currentTime - int64(cl.config.SemaphoreExpiry.Seconds())

	_, err := cl.redis.Client().ZRemRangeByScore(ctx, semaphoreKey, "-inf", strconv.FormatInt(expiredBefore, 10)).Result()
	if err != nil {
		return 0, fmt.Errorf("failed to clean up expired slots: %w", err)
	}

	// Get current count
	count, err := cl.redis.Client().ZCard(ctx, semaphoreKey).Result()
	if err != nil {
		return 0, fmt.Errorf("failed to get current slot count: %w", err)
	}

	return int(count), nil
}

// GetStats returns concurrency statistics for endpoints
func (cl *ConcurrencyLimiter) GetStats(ctx context.Context, endpointIDs []string) (map[string]*ConcurrencyStats, error) {
	stats := make(map[string]*ConcurrencyStats)

	for _, endpointID := range endpointIDs {
		count, err := cl.GetCurrentCount(ctx, endpointID)
		if err != nil {
			// Log error but continue with other endpoints
			logger := observability.GetLogger(ctx)
			logger.Error("Failed to get concurrency count for endpoint",
				"endpoint_id", endpointID, "error", err)
			continue
		}

		stats[endpointID] = &ConcurrencyStats{
			EndpointID:  endpointID,
			ActiveSlots: count,
			CheckedAt:   time.Now(),
		}
	}

	return stats, nil
}

// cleanupLoop periodically cleans up expired semaphore entries
func (cl *ConcurrencyLimiter) cleanupLoop() {
	ticker := time.NewTicker(cl.config.CleanupInterval)
	defer ticker.Stop()

	for range ticker.C {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := cl.cleanupExpiredSlots(ctx); err != nil {
			// Log error but continue cleanup loop
			logger := observability.GetLogger(ctx)
			logger.Error("Failed to cleanup expired concurrency slots", "error", err)
		}
		cancel()
	}
}

// cleanupExpiredSlots removes expired semaphore entries across all endpoints
func (cl *ConcurrencyLimiter) cleanupExpiredSlots(ctx context.Context) error {
	pattern := cl.getSemaphoreKey("*")

	// Scan for all semaphore keys
	iter := cl.redis.Client().Scan(ctx, 0, pattern, 100).Iterator()

	currentTime := time.Now().Unix()
	expiredBefore := currentTime - int64(cl.config.SemaphoreExpiry.Seconds())

	for iter.Next(ctx) {
		semaphoreKey := iter.Val()

		// Remove expired entries from this semaphore
		removed, err := cl.redis.Client().ZRemRangeByScore(ctx, semaphoreKey,
			"-inf", strconv.FormatInt(expiredBefore, 10)).Result()
		if err != nil {
			return fmt.Errorf("failed to cleanup semaphore %s: %w", semaphoreKey, err)
		}

		if removed > 0 {
			logger := observability.GetLogger(ctx)
			logger.Debug("Cleaned up expired concurrency slots",
				"semaphore_key", semaphoreKey, "removed_count", removed)
		}

		// Remove empty semaphores
		count, err := cl.redis.Client().ZCard(ctx, semaphoreKey).Result()
		if err == nil && count == 0 {
			cl.redis.Client().Del(ctx, semaphoreKey)
		}
	}

	return iter.Err()
}

// getSemaphoreKey generates Redis key for endpoint semaphore
func (cl *ConcurrencyLimiter) getSemaphoreKey(endpointID string) string {
	return fmt.Sprintf("relayx:concurrency:%s", endpointID)
}

// ConcurrencySlot represents an acquired concurrency slot
type ConcurrencySlot struct {
	EndpointID string    `json:"endpoint_id"`
	SlotID     string    `json:"slot_id"`
	AcquiredAt time.Time `json:"acquired_at"`
	limiter    *ConcurrencyLimiter
}

// Release releases the concurrency slot
func (cs *ConcurrencySlot) Release(ctx context.Context) error {
	return cs.limiter.ReleaseSlot(ctx, cs)
}

// ConcurrencyStats represents concurrency statistics for an endpoint
type ConcurrencyStats struct {
	EndpointID  string    `json:"endpoint_id"`
	ActiveSlots int       `json:"active_slots"`
	CheckedAt   time.Time `json:"checked_at"`
}

// ConcurrencyManager wraps the limiter with additional management functionality
type ConcurrencyManager struct {
	limiter *ConcurrencyLimiter
	// Cache for endpoint limits to avoid repeated database queries
	limitCache map[string]int
}

// NewConcurrencyManager creates a new concurrency manager
func NewConcurrencyManager(redisClient *redis.Client, config *ConcurrencyConfig) *ConcurrencyManager {
	return &ConcurrencyManager{
		limiter:    NewConcurrencyLimiter(redisClient, config),
		limitCache: make(map[string]int),
	}
}

// AcquireForEndpoint acquires a slot using the endpoint's configured concurrency limit
func (cm *ConcurrencyManager) AcquireForEndpoint(ctx context.Context, endpointID string, endpointConcurrency int) (*ConcurrencySlot, error) {
	// Use endpoint's configured concurrency or fall back to cache/default
	limit := endpointConcurrency
	if limit <= 0 {
		if cachedLimit, exists := cm.limitCache[endpointID]; exists {
			limit = cachedLimit
		} else {
			limit = cm.limiter.config.DefaultLimit
		}
	}

	// Cache the limit for future use
	cm.limitCache[endpointID] = limit

	return cm.limiter.TryAcquireSlot(ctx, endpointID, limit)
}

// UpdateEndpointLimit updates the cached concurrency limit for an endpoint
func (cm *ConcurrencyManager) UpdateEndpointLimit(endpointID string, limit int) {
	if limit > 0 {
		cm.limitCache[endpointID] = limit
	} else {
		delete(cm.limitCache, endpointID)
	}
}

// GetLimiter returns the underlying concurrency limiter
func (cm *ConcurrencyManager) GetLimiter() *ConcurrencyLimiter {
	return cm.limiter
}
