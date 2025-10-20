package redis

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/relayx/internal/config"
)

type Client struct {
	rdb    *redis.Client
	config *config.Config
}

func NewClient(cfg *config.Config) (*Client, error) {
	opts, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return nil, fmt.Errorf("failed to parse Redis URL: %w", err)
	}

	// Configure connection pool
	opts.PoolSize = 10
	opts.MinIdleConns = 5
	opts.PoolTimeout = 5 * time.Second
	opts.ConnMaxIdleTime = 10 * time.Minute

	rdb := redis.NewClient(opts)

	return &Client{
		rdb:    rdb,
		config: cfg,
	}, nil
}

func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

func (c *Client) Close() error {
	return c.rdb.Close()
}

func (c *Client) Client() *redis.Client {
	return c.rdb
}

// Health checks Redis connectivity
func (c *Client) Health(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if err := c.rdb.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Redis health check failed: %w", err)
	}

	return nil
}

// Stats returns Redis connection pool statistics
func (c *Client) Stats() *redis.PoolStats {
	return c.rdb.PoolStats()
}

// Key namespace helpers
func (c *Client) Key(parts ...string) string {
	key := "relayx"
	for _, part := range parts {
		key += ":" + part
	}
	return key
}

// Idempotency cache operations
func (c *Client) SetIdempotency(ctx context.Context, tenantID, key, eventID string, ttl time.Duration) error {
	redisKey := c.Key("idemp", tenantID, key)
	return c.rdb.Set(ctx, redisKey, eventID, ttl).Err()
}

func (c *Client) GetIdempotency(ctx context.Context, tenantID, key string) (string, error) {
	redisKey := c.Key("idemp", tenantID, key)
	result := c.rdb.Get(ctx, redisKey)
	if result.Err() != nil {
		if result.Err() == redis.Nil {
			return "", nil // Not found
		}
		return "", result.Err()
	}
	return result.Val(), nil
}

// Endpoint concurrency limiting
func (c *Client) IncrEndpointConcurrency(ctx context.Context, endpointID string) (int64, error) {
	key := c.Key("epcon", endpointID)
	return c.rdb.Incr(ctx, key).Result()
}

func (c *Client) DecrEndpointConcurrency(ctx context.Context, endpointID string) error {
	key := c.Key("epcon", endpointID)
	return c.rdb.Decr(ctx, key).Err()
}

func (c *Client) GetEndpointConcurrency(ctx context.Context, endpointID string) (int64, error) {
	key := c.Key("epcon", endpointID)
	result := c.rdb.Get(ctx, key)
	if result.Err() != nil {
		if result.Err() == redis.Nil {
			return 0, nil
		}
		return 0, result.Err()
	}
	return result.Int64()
}

// Distributed locks
func (c *Client) AcquireLock(ctx context.Context, lockKey string, ttl time.Duration) (bool, error) {
	key := c.Key("lock", lockKey)
	result := c.rdb.SetNX(ctx, key, "locked", ttl)
	return result.Val(), result.Err()
}

func (c *Client) ReleaseLock(ctx context.Context, lockKey string) error {
	key := c.Key("lock", lockKey)
	return c.rdb.Del(ctx, key).Err()
}

// Circuit breaker state (alternative to DB storage)
func (c *Client) SetCircuitBreakerState(ctx context.Context, endpointID string, state map[string]interface{}, ttl time.Duration) error {
	key := c.Key("cb", endpointID)
	return c.rdb.HMSet(ctx, key, state).Err()
}

func (c *Client) GetCircuitBreakerState(ctx context.Context, endpointID string) (map[string]string, error) {
	key := c.Key("cb", endpointID)
	return c.rdb.HGetAll(ctx, key).Result()
}

// WebSocket presence (for clustering)
func (c *Client) AddWSConnection(ctx context.Context, tenantID, topic, connID string) error {
	key := c.Key("ws", tenantID, topic)
	return c.rdb.SAdd(ctx, key, connID).Err()
}

func (c *Client) RemoveWSConnection(ctx context.Context, tenantID, topic, connID string) error {
	key := c.Key("ws", tenantID, topic)
	return c.rdb.SRem(ctx, key, connID).Err()
}

func (c *Client) GetWSConnections(ctx context.Context, tenantID, topic string) ([]string, error) {
	key := c.Key("ws", tenantID, topic)
	return c.rdb.SMembers(ctx, key).Result()
}

// Cleanup expired keys (called periodically)
func (c *Client) Cleanup(ctx context.Context) error {
	// This is a placeholder - Redis handles TTL automatically
	// But we might want to clean up any keys without TTL
	slog.Debug("Redis cleanup completed")
	return nil
}
