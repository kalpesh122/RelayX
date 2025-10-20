package validate

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/pkg/errors"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// CacheEntry represents a cached compiled schema
type CacheEntry struct {
	Schema    *jsonschema.Schema
	CreatedAt time.Time
	AccessAt  time.Time
	HitCount  int64
}

// SchemaCache provides in-memory caching for compiled JSON schemas
type SchemaCache struct {
	mu      sync.RWMutex
	entries map[string]*CacheEntry
	
	// Configuration
	maxSize int
	ttl     time.Duration
	
	// Metrics
	cacheHits   metric.Int64Counter
	cacheMisses metric.Int64Counter
	cacheSize   metric.Int64Gauge
	evictions   metric.Int64Counter
}

// NewSchemaCache creates a new schema cache
func NewSchemaCache() (*SchemaCache, error) {
	cacheHits, err := meter.Int64Counter(
		"contract_schema_cache_hits_total",
		metric.WithDescription("Total number of schema cache hits"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache hits counter")
	}

	cacheMisses, err := meter.Int64Counter(
		"contract_schema_cache_misses_total",
		metric.WithDescription("Total number of schema cache misses"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache misses counter")
	}

	cacheSize, err := meter.Int64Gauge(
		"contract_schema_cache_size",
		metric.WithDescription("Current number of entries in schema cache"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache size gauge")
	}

	evictions, err := meter.Int64Counter(
		"contract_schema_cache_evictions_total",
		metric.WithDescription("Total number of cache evictions"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create evictions counter")
	}

	return &SchemaCache{
		entries:     make(map[string]*CacheEntry),
		maxSize:     1000,  // Max 1000 compiled schemas
		ttl:         30 * time.Minute, // 30 minute TTL
		cacheHits:   cacheHits,
		cacheMisses: cacheMisses,
		cacheSize:   cacheSize,
		evictions:   evictions,
	}, nil
}

// GetCompiledSchema retrieves a compiled schema from cache
func (c *SchemaCache) GetCompiledSchema(ctx context.Context, subscriptionID string, version int) (*jsonschema.Schema, error) {
	ctx, span := tracer.Start(ctx, "schema_cache_get")
	defer span.End()

	key := c.makeKey(subscriptionID, version)
	
	span.SetAttributes(
		attribute.String("cache_key", key),
		attribute.String("subscription_id", subscriptionID),
		attribute.Int("schema_version", version),
	)

	c.mu.RLock()
	entry, exists := c.entries[key]
	c.mu.RUnlock()

	if !exists {
		c.cacheMisses.Add(ctx, 1)
		span.SetAttributes(attribute.Bool("cache_hit", false))
		return nil, fmt.Errorf("schema not found in cache: %s", key)
	}

	// Check TTL
	if time.Since(entry.CreatedAt) > c.ttl {
		c.mu.Lock()
		delete(c.entries, key)
		c.mu.Unlock()
		
		c.cacheMisses.Add(ctx, 1)
		span.SetAttributes(attribute.Bool("cache_hit", false))
		return nil, fmt.Errorf("schema expired in cache: %s", key)
	}

	// Update access time and hit count
	c.mu.Lock()
	entry.AccessAt = time.Now()
	entry.HitCount++
	c.mu.Unlock()

	c.cacheHits.Add(ctx, 1)
	span.SetAttributes(
		attribute.Bool("cache_hit", true),
		attribute.Int64("hit_count", entry.HitCount),
	)

	return entry.Schema, nil
}

// SetCompiledSchema stores a compiled schema in cache
func (c *SchemaCache) SetCompiledSchema(ctx context.Context, subscriptionID string, version int, schema *jsonschema.Schema) error {
	ctx, span := tracer.Start(ctx, "schema_cache_set")
	defer span.End()

	key := c.makeKey(subscriptionID, version)
	
	span.SetAttributes(
		attribute.String("cache_key", key),
		attribute.String("subscription_id", subscriptionID),
		attribute.Int("schema_version", version),
	)

	c.mu.Lock()
	defer c.mu.Unlock()

	// Evict if cache is full
	if len(c.entries) >= c.maxSize {
		c.evictLRU(ctx)
	}

	// Store entry
	entry := &CacheEntry{
		Schema:    schema,
		CreatedAt: time.Now(),
		AccessAt:  time.Now(),
		HitCount:  0,
	}
	
	c.entries[key] = entry
	c.cacheSize.Record(ctx, int64(len(c.entries)))

	span.SetAttributes(attribute.Int("cache_size", len(c.entries)))

	return nil
}

// InvalidateSchema removes a schema from cache
func (c *SchemaCache) InvalidateSchema(ctx context.Context, subscriptionID string, version int) {
	ctx, span := tracer.Start(ctx, "schema_cache_invalidate")
	defer span.End()

	key := c.makeKey(subscriptionID, version)
	
	span.SetAttributes(
		attribute.String("cache_key", key),
		attribute.String("subscription_id", subscriptionID),
		attribute.Int("schema_version", version),
	)

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.entries[key]; exists {
		delete(c.entries, key)
		c.cacheSize.Record(ctx, int64(len(c.entries)))
		span.SetAttributes(attribute.Bool("invalidated", true))
	}
}

// InvalidateSubscription removes all schemas for a subscription
func (c *SchemaCache) InvalidateSubscription(ctx context.Context, subscriptionID string) {
	ctx, span := tracer.Start(ctx, "schema_cache_invalidate_subscription")
	defer span.End()

	span.SetAttributes(attribute.String("subscription_id", subscriptionID))

	c.mu.Lock()
	defer c.mu.Unlock()

	removed := 0
	for key := range c.entries {
		if c.keyMatchesSubscription(key, subscriptionID) {
			delete(c.entries, key)
			removed++
		}
	}

	c.cacheSize.Record(ctx, int64(len(c.entries)))
	span.SetAttributes(attribute.Int("removed_count", removed))
}

// ClearExpired removes expired entries from cache
func (c *SchemaCache) ClearExpired(ctx context.Context) {
	ctx, span := tracer.Start(ctx, "schema_cache_clear_expired")
	defer span.End()

	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()
	removed := 0

	for key, entry := range c.entries {
		if now.Sub(entry.CreatedAt) > c.ttl {
			delete(c.entries, key)
			removed++
		}
	}

	if removed > 0 {
		c.evictions.Add(ctx, int64(removed))
		c.cacheSize.Record(ctx, int64(len(c.entries)))
	}

	span.SetAttributes(
		attribute.Int("removed_count", removed),
		attribute.Int("cache_size", len(c.entries)),
	)
}

// GetStats returns cache statistics
func (c *SchemaCache) GetStats() map[string]interface{} {
	c.mu.RLock()
	defer c.mu.RUnlock()

	return map[string]interface{}{
		"size":     len(c.entries),
		"max_size": c.maxSize,
		"ttl_seconds": int(c.ttl.Seconds()),
	}
}

// Private methods

func (c *SchemaCache) makeKey(subscriptionID string, version int) string {
	return fmt.Sprintf("%s:v%d", subscriptionID, version)
}

func (c *SchemaCache) keyMatchesSubscription(key, subscriptionID string) bool {
	prefix := subscriptionID + ":"
	return len(key) > len(prefix) && key[:len(prefix)] == prefix
}

func (c *SchemaCache) evictLRU(ctx context.Context) {
	if len(c.entries) == 0 {
		return
	}

	// Find least recently used entry
	var oldestKey string
	var oldestTime time.Time
	
	first := true
	for key, entry := range c.entries {
		if first || entry.AccessAt.Before(oldestTime) {
			oldestKey = key
			oldestTime = entry.AccessAt
			first = false
		}
	}

	// Remove oldest entry
	if oldestKey != "" {
		delete(c.entries, oldestKey)
		c.evictions.Add(ctx, 1)
	}
}

// StartCleanupWorker starts a background goroutine to clean expired entries
func (c *SchemaCache) StartCleanupWorker(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute) // Clean every 5 minutes
	
	go func() {
		defer ticker.Stop()
		
		for {
			select {
			case <-ticker.C:
				c.ClearExpired(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}