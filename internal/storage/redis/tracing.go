package redis

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/relayx/internal/observability"
)

// TracedClient wraps Redis operations with tracing
type TracedClient struct {
	client *redis.Client
}

// NewTracedClient creates a new traced Redis client
func NewTracedClient(client *redis.Client) *TracedClient {
	return &TracedClient{client: client}
}

// Get executes GET command with tracing
func (tc *TracedClient) Get(ctx context.Context, key string) *redis.StringCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "GET", key)
	defer span.End()

	start := time.Now()
	result := tc.client.Get(ctx, key)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	// Record metrics
	success := result.Err() == nil || result.Err() == redis.Nil
	observability.RecordRedisCommand(ctx, "GET", duration, success)

	if result.Err() != nil && result.Err() != redis.Nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Set executes SET command with tracing
func (tc *TracedClient) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "SET", key)
	defer span.End()

	start := time.Now()
	result := tc.client.Set(ctx, key, value, expiration)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Del executes DEL command with tracing
func (tc *TracedClient) Del(ctx context.Context, keys ...string) *redis.IntCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "DEL", keys[0])
	defer span.End()

	start := time.Now()
	result := tc.client.Del(ctx, keys...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Incr executes INCR command with tracing
func (tc *TracedClient) Incr(ctx context.Context, key string) *redis.IntCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "INCR", key)
	defer span.End()

	start := time.Now()
	result := tc.client.Incr(ctx, key)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Eval executes EVAL command with tracing
func (tc *TracedClient) Eval(ctx context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	ctx, span := observability.TraceRedisOperation(ctx, "EVAL", "script")
	defer span.End()

	start := time.Now()
	result := tc.client.Eval(ctx, script, keys, args...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Exists executes EXISTS command with tracing
func (tc *TracedClient) Exists(ctx context.Context, keys ...string) *redis.IntCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "EXISTS", keys[0])
	defer span.End()

	start := time.Now()
	result := tc.client.Exists(ctx, keys...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Expire executes EXPIRE command with tracing
func (tc *TracedClient) Expire(ctx context.Context, key string, expiration time.Duration) *redis.BoolCmd {
	ctx, span := observability.TraceRedisOperation(ctx, "EXPIRE", key)
	defer span.End()

	start := time.Now()
	result := tc.client.Expire(ctx, key, expiration)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if result.Err() != nil {
		observability.SetSpanError(ctx, result.Err())
	}

	return result
}

// Pipeline creates a traced pipeline
func (tc *TracedClient) Pipeline() *TracedPipeline {
	return &TracedPipeline{
		pipe: tc.client.Pipeline(),
	}
}

// TracedPipeline wraps Redis pipeline with tracing
type TracedPipeline struct {
	pipe redis.Pipeliner
}

// Exec executes pipeline with tracing
func (tp *TracedPipeline) Exec(ctx context.Context) ([]redis.Cmder, error) {
	ctx, span := observability.TraceRedisOperation(ctx, "PIPELINE", "batch")
	defer span.End()

	start := time.Now()
	result, err := tp.pipe.Exec(ctx)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrRedisDuration.Int64(duration.Milliseconds()),
	)

	if err != nil {
		observability.SetSpanError(ctx, err)
	}

	return result, err
}

// Add common pipeline methods
func (tp *TracedPipeline) Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd {
	return tp.pipe.Set(ctx, key, value, expiration)
}

func (tp *TracedPipeline) Incr(ctx context.Context, key string) *redis.IntCmd {
	return tp.pipe.Incr(ctx, key)
}
