package redis

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// RateLimiter implements token bucket rate limiting using Redis
type RateLimiter struct {
	client *Client
}

func NewRateLimiter(client *Client) *RateLimiter {
	return &RateLimiter{
		client: client,
	}
}

// RateLimitConfig defines rate limiting parameters
type RateLimitConfig struct {
	Rate  int           // tokens per second
	Burst int           // bucket size
	TTL   time.Duration // key expiration
}

// RateLimitResult contains the result of a rate limit check
type RateLimitResult struct {
	Allowed    bool
	Remaining  int64
	ResetTime  time.Time
	RetryAfter time.Duration
}

// tokenBucketLuaScript implements token bucket algorithm in Lua
const tokenBucketLuaScript = `
local key = KEYS[1]
local rate = tonumber(ARGV[1])
local burst = tonumber(ARGV[2])
local ttl = tonumber(ARGV[3])
local now = tonumber(ARGV[4])
local cost = tonumber(ARGV[5] or 1)

local bucket = redis.call('HMGET', key, 'tokens', 'last_refill')
local tokens = tonumber(bucket[1])
local last_refill = tonumber(bucket[2])

if tokens == nil then
    tokens = burst
    last_refill = now
end

-- Calculate tokens to add based on elapsed time
local elapsed = (now - last_refill) / 1000000000.0 -- convert to seconds
local tokens_to_add = math.floor(elapsed * rate)
tokens = math.min(burst, tokens + tokens_to_add)

local allowed = 0
local remaining = tokens
local retry_after = 0

if tokens >= cost then
    tokens = tokens - cost
    allowed = 1
    remaining = tokens
else
    -- Calculate how long to wait for enough tokens
    retry_after = math.ceil((cost - tokens) / rate)
end

-- Update the bucket
redis.call('HMSET', key, 'tokens', tokens, 'last_refill', now)
redis.call('EXPIRE', key, ttl)

return {allowed, remaining, retry_after}
`

// Check performs a rate limit check for the given key
func (rl *RateLimiter) Check(ctx context.Context, key string, config RateLimitConfig) (*RateLimitResult, error) {
	return rl.CheckN(ctx, key, config, 1)
}

// CheckN performs a rate limit check consuming N tokens
func (rl *RateLimiter) CheckN(ctx context.Context, key string, config RateLimitConfig, tokens int) (*RateLimitResult, error) {
	redisKey := rl.client.Key("rl", key)
	now := time.Now().UnixNano()

	result := rl.client.rdb.Eval(ctx, tokenBucketLuaScript, []string{redisKey},
		config.Rate, config.Burst, int64(config.TTL.Seconds()), now, tokens)

	if result.Err() != nil {
		return nil, fmt.Errorf("rate limit check failed: %w", result.Err())
	}

	values, ok := result.Val().([]interface{})
	if !ok || len(values) != 3 {
		return nil, fmt.Errorf("unexpected rate limit result format")
	}

	allowed := values[0].(int64) == 1
	remaining := values[1].(int64)
	retryAfter := time.Duration(values[2].(int64)) * time.Second

	resetTime := time.Now().Add(retryAfter)
	if allowed {
		resetTime = time.Now().Add(time.Duration(remaining/int64(config.Rate)) * time.Second)
	}

	return &RateLimitResult{
		Allowed:    allowed,
		Remaining:  remaining,
		ResetTime:  resetTime,
		RetryAfter: retryAfter,
	}, nil
}

// CheckTenant checks rate limit for a specific tenant
func (rl *RateLimiter) CheckTenant(ctx context.Context, tenantID string, rps, burst int) (*RateLimitResult, error) {
	config := RateLimitConfig{
		Rate:  rps,
		Burst: burst,
		TTL:   time.Minute,
	}
	return rl.Check(ctx, "tenant:"+tenantID, config)
}

// CheckGlobal checks global rate limit
func (rl *RateLimiter) CheckGlobal(ctx context.Context, rps, burst int) (*RateLimitResult, error) {
	config := RateLimitConfig{
		Rate:  rps,
		Burst: burst,
		TTL:   time.Minute,
	}
	return rl.Check(ctx, "global", config)
}

// CheckIP checks rate limit per IP address
func (rl *RateLimiter) CheckIP(ctx context.Context, ip string, rps, burst int) (*RateLimitResult, error) {
	config := RateLimitConfig{
		Rate:  rps,
		Burst: burst,
		TTL:   5 * time.Minute,
	}
	return rl.Check(ctx, "ip:"+ip, config)
}

// Reset removes rate limit state for a key
func (rl *RateLimiter) Reset(ctx context.Context, key string) error {
	redisKey := rl.client.Key("rl", key)
	return rl.client.rdb.Del(ctx, redisKey).Err()
}

// GetState returns current state of rate limiter for debugging
func (rl *RateLimiter) GetState(ctx context.Context, key string) (map[string]string, error) {
	redisKey := rl.client.Key("rl", key)
	return rl.client.rdb.HGetAll(ctx, redisKey).Result()
}

// FixedWindowCounter implements fixed window rate limiting (simpler alternative)
func (rl *RateLimiter) FixedWindowCheck(ctx context.Context, key string, limit int, window time.Duration) (*RateLimitResult, error) {
	// Use current time window as part of key
	windowStart := time.Now().Truncate(window).Unix()
	redisKey := rl.client.Key("fw", key, fmt.Sprintf("%d", windowStart))

	pipe := rl.client.rdb.Pipeline()
	incrCmd := pipe.Incr(ctx, redisKey)
	pipe.Expire(ctx, redisKey, window)

	_, err := pipe.Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("fixed window check failed: %w", err)
	}

	current := incrCmd.Val()
	allowed := current <= int64(limit)
	remaining := int64(limit) - current
	if remaining < 0 {
		remaining = 0
	}

	resetTime := time.Unix(windowStart, 0).Add(window)
	retryAfter := time.Until(resetTime)

	return &RateLimitResult{
		Allowed:    allowed,
		Remaining:  remaining,
		ResetTime:  resetTime,
		RetryAfter: retryAfter,
	}, nil
}

// SlidingWindowLog implements sliding window log rate limiting (more accurate but memory intensive)
func (rl *RateLimiter) SlidingWindowCheck(ctx context.Context, key string, limit int, window time.Duration) (*RateLimitResult, error) {
	redisKey := rl.client.Key("sw", key)
	now := time.Now()
	windowStart := now.Add(-window)

	pipe := rl.client.rdb.Pipeline()

	// Remove old entries
	pipe.ZRemRangeByScore(ctx, redisKey, "0", fmt.Sprintf("%d", windowStart.UnixNano()))

	// Count current entries
	countCmd := pipe.ZCard(ctx, redisKey)

	// Add current request
	pipe.ZAdd(ctx, redisKey, redis.Z{Score: float64(now.UnixNano()), Member: now.UnixNano()})

	// Set expiration
	pipe.Expire(ctx, redisKey, window+time.Minute) // Extra buffer for cleanup

	_, err := pipe.Exec(ctx)
	if err != nil {
		return nil, fmt.Errorf("sliding window check failed: %w", err)
	}

	current := countCmd.Val() + 1 // +1 for the current request we just added
	allowed := current <= int64(limit)
	remaining := int64(limit) - current
	if remaining < 0 {
		remaining = 0
	}

	// For sliding window, reset time is when the oldest request expires
	oldestTime := now
	if current > int64(limit) {
		// If we're over limit, need to wait for oldest request to expire
		oldestTime = windowStart
	}
	resetTime := oldestTime.Add(window)
	retryAfter := time.Until(resetTime)

	return &RateLimitResult{
		Allowed:    allowed,
		Remaining:  remaining,
		ResetTime:  resetTime,
		RetryAfter: retryAfter,
	}, nil
}
