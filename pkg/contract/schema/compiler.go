package schema

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/pkg/errors"
	"github.com/santhosh-tekuri/jsonschema/v5"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/contract/store"
	"github.com/relayx/backend/pkg/contract/types"
)

var (
	tracer = otel.Tracer("contract/schema")
	meter  = otel.Meter("contract/schema")
)

// Compiler handles JSON Schema compilation with performance optimization
type Compiler struct {
	store               *store.Store
	globalCompiler      *jsonschema.Compiler
	compilationCache    sync.Map
	
	// Metrics
	compilationCounter  metric.Int64Counter
	compilationDuration metric.Int64Histogram
	cacheHits          metric.Int64Counter
}

// CompilerOptions configures the schema compiler
type CompilerOptions struct {
	Draft           jsonschema.Draft
	EnableCaching   bool
	CacheTTL        time.Duration
	MaxCacheSize    int
}

// DefaultOptions returns default compiler options
func DefaultOptions() *CompilerOptions {
	return &CompilerOptions{
		Draft:         jsonschema.Draft2020_12,
		EnableCaching: true,
		CacheTTL:      30 * time.Minute,
		MaxCacheSize:  1000,
	}
}

// CachedSchema represents a cached compiled schema
type CachedSchema struct {
	Schema     *jsonschema.Schema
	CompiledAt time.Time
	AccessedAt time.Time
}

// New creates a new schema compiler
func New(store *store.Store, opts *CompilerOptions) (*Compiler, error) {
	if opts == nil {
		opts = DefaultOptions()
	}

	compilationCounter, err := meter.Int64Counter(
		"contract_schema_compilations_total",
		metric.WithDescription("Total number of schema compilations"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create compilation counter")
	}

	compilationDuration, err := meter.Int64Histogram(
		"contract_schema_compilation_duration_ms",
		metric.WithDescription("Schema compilation duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create compilation duration histogram")
	}

	cacheHits, err := meter.Int64Counter(
		"contract_schema_compilation_cache_hits_total",
		metric.WithDescription("Total number of schema compilation cache hits"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create cache hits counter")
	}

	// Create global compiler with optimizations
	globalCompiler := jsonschema.NewCompiler()
	globalCompiler.Draft = opts.Draft
	
	// Enable format validation for better error messages
	globalCompiler.RegisterFormat("email", func(value interface{}) bool {
		// Basic email validation - production would use proper regex
		if str, ok := value.(string); ok {
			return len(str) > 0 && len(str) < 255
		}
		return false
	})

	return &Compiler{
		store:               store,
		globalCompiler:      globalCompiler,
		compilationCache:    sync.Map{},
		compilationCounter:  compilationCounter,
		compilationDuration: compilationDuration,
		cacheHits:          cacheHits,
	}, nil
}

// CompileSchema compiles a JSON schema with caching
func (c *Compiler) CompileSchema(ctx context.Context, schemaID string, version int) (*jsonschema.Schema, error) {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "compile_schema")
	defer span.End()

	span.SetAttributes(
		attribute.String("schema_id", schemaID),
		attribute.Int("version", version),
	)

	cacheKey := c.makeCacheKey(schemaID, version)

	// Check cache first
	if cached, ok := c.compilationCache.Load(cacheKey); ok {
		cachedSchema := cached.(*CachedSchema)
		
		// Update access time
		cachedSchema.AccessedAt = time.Now()
		c.compilationCache.Store(cacheKey, cachedSchema)
		
		c.cacheHits.Add(ctx, 1)
		span.SetAttributes(attribute.Bool("cache_hit", true))
		
		return cachedSchema.Schema, nil
	}

	// Cache miss - compile schema
	span.SetAttributes(attribute.Bool("cache_hit", false))

	schemaVersion, err := c.store.GetSchemaVersion(ctx, schemaID, version)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get schema version")
	}

	// Create compiler instance for this schema
	compiler := jsonschema.NewCompiler()
	compiler.Draft = c.globalCompiler.Draft

	// Copy format validators
	for name, validator := range c.globalCompiler.Formats {
		compiler.RegisterFormat(name, validator)
	}

	// Add schema resource
	if err := compiler.AddResource("schema.json", schemaVersion.JSON); err != nil {
		return nil, errors.Wrap(err, "failed to add schema resource")
	}

	// Compile schema
	compiledSchema, err := compiler.Compile("schema.json")
	if err != nil {
		return nil, errors.Wrap(err, "failed to compile schema")
	}

	// Cache the compiled schema
	cached := &CachedSchema{
		Schema:     compiledSchema,
		CompiledAt: time.Now(),
		AccessedAt: time.Now(),
	}
	c.compilationCache.Store(cacheKey, cached)

	// Record metrics
	duration := time.Since(start).Milliseconds()
	c.compilationDuration.Record(ctx, duration)
	c.compilationCounter.Add(ctx, 1)

	span.SetAttributes(
		attribute.Int64("compilation_duration_ms", duration),
	)

	return compiledSchema, nil
}

// ValidateSchemaCompatibility checks if a new schema version is compatible
func (c *Compiler) ValidateSchemaCompatibility(ctx context.Context, schemaID string, newVersion int, newSchema json.RawMessage, compatibility string) error {
	ctx, span := tracer.Start(ctx, "validate_schema_compatibility")
	defer span.End()

	span.SetAttributes(
		attribute.String("schema_id", schemaID),
		attribute.Int("new_version", newVersion),
		attribute.String("compatibility", compatibility),
	)

	// Get previous version for compatibility check
	if newVersion > 1 {
		prevVersion := newVersion - 1
		prevSchemaVersion, err := c.store.GetSchemaVersion(ctx, schemaID, prevVersion)
		if err != nil {
			return errors.Wrap(err, "failed to get previous schema version")
		}

		compatible, err := c.checkCompatibility(ctx, prevSchemaVersion.JSON, newSchema, compatibility)
		if err != nil {
			return errors.Wrap(err, "compatibility check failed")
		}

		if !compatible {
			return errors.Errorf("schema version %d is not %s compatible with version %d", 
				newVersion, compatibility, prevVersion)
		}

		span.SetAttributes(attribute.Bool("compatible", true))
	}

	return nil
}

// checkCompatibility performs schema compatibility analysis
func (c *Compiler) checkCompatibility(ctx context.Context, oldSchema, newSchema json.RawMessage, mode string) (bool, error) {
	ctx, span := tracer.Start(ctx, "check_compatibility")
	defer span.End()

	span.SetAttributes(attribute.String("mode", mode))

	// Parse schemas for comparison
	var oldSchemaData, newSchemaData map[string]interface{}
	
	if err := json.Unmarshal(oldSchema, &oldSchemaData); err != nil {
		return false, errors.Wrap(err, "failed to parse old schema")
	}
	
	if err := json.Unmarshal(newSchema, &newSchemaData); err != nil {
		return false, errors.Wrap(err, "failed to parse new schema")
	}

	switch mode {
	case "backward":
		return c.isBackwardCompatible(oldSchemaData, newSchemaData), nil
	case "forward":
		return c.isForwardCompatible(oldSchemaData, newSchemaData), nil
	case "full":
		backward := c.isBackwardCompatible(oldSchemaData, newSchemaData)
		forward := c.isForwardCompatible(oldSchemaData, newSchemaData)
		return backward && forward, nil
	case "none":
		return true, nil // No compatibility checks
	default:
		return false, errors.Errorf("unknown compatibility mode: %s", mode)
	}
}

// isBackwardCompatible checks if new schema can validate old data
func (c *Compiler) isBackwardCompatible(oldSchema, newSchema map[string]interface{}) bool {
	// Simplified backward compatibility check
	// Production implementation would be more comprehensive
	
	// Check if required fields were added
	oldRequired := getStringArray(oldSchema, "required")
	newRequired := getStringArray(newSchema, "required")
	
	// New schema should not add required fields
	for _, field := range newRequired {
		if !contains(oldRequired, field) {
			return false
		}
	}
	
	// Check property types haven't changed incompatibly
	oldProps := getObject(oldSchema, "properties")
	newProps := getObject(newSchema, "properties")
	
	for propName, oldProp := range oldProps {
		if newProp, exists := newProps[propName]; exists {
			oldType := getString(oldProp.(map[string]interface{}), "type")
			newType := getString(newProp.(map[string]interface{}), "type")
			
			if oldType != "" && newType != "" && oldType != newType {
				return false
			}
		}
	}
	
	return true
}

// isForwardCompatible checks if old schema can validate new data
func (c *Compiler) isForwardCompatible(oldSchema, newSchema map[string]interface{}) bool {
	// Simplified forward compatibility check
	// Production implementation would be more comprehensive
	
	// Check if required fields were removed
	oldRequired := getStringArray(oldSchema, "required")
	newRequired := getStringArray(newSchema, "required")
	
	// Old schema should not require fields not in new schema
	for _, field := range oldRequired {
		if !contains(newRequired, field) {
			return false
		}
	}
	
	return true
}

// InvalidateCache removes cached schemas for a schema ID
func (c *Compiler) InvalidateCache(ctx context.Context, schemaID string) {
	ctx, span := tracer.Start(ctx, "invalidate_cache")
	defer span.End()

	span.SetAttributes(attribute.String("schema_id", schemaID))

	removed := 0
	c.compilationCache.Range(func(key, value interface{}) bool {
		keyStr := key.(string)
		if c.cacheKeyMatches(keyStr, schemaID) {
			c.compilationCache.Delete(key)
			removed++
		}
		return true
	})

	span.SetAttributes(attribute.Int("removed_count", removed))
}

// ClearExpiredCache removes expired entries from cache
func (c *Compiler) ClearExpiredCache(ctx context.Context, ttl time.Duration) {
	ctx, span := tracer.Start(ctx, "clear_expired_cache")
	defer span.End()

	now := time.Now()
	removed := 0

	c.compilationCache.Range(func(key, value interface{}) bool {
		cached := value.(*CachedSchema)
		if now.Sub(cached.CompiledAt) > ttl {
			c.compilationCache.Delete(key)
			removed++
		}
		return true
	})

	span.SetAttributes(attribute.Int("removed_count", removed))
}

// Private helper methods

func (c *Compiler) makeCacheKey(schemaID string, version int) string {
	return schemaID + ":" + string(rune(version))
}

func (c *Compiler) cacheKeyMatches(cacheKey, schemaID string) bool {
	return len(cacheKey) > len(schemaID) && cacheKey[:len(schemaID)] == schemaID
}

func getStringArray(obj map[string]interface{}, key string) []string {
	if arr, ok := obj[key].([]interface{}); ok {
		result := make([]string, 0, len(arr))
		for _, item := range arr {
			if str, ok := item.(string); ok {
				result = append(result, str)
			}
		}
		return result
	}
	return nil
}

func getObject(obj map[string]interface{}, key string) map[string]interface{} {
	if nested, ok := obj[key].(map[string]interface{}); ok {
		return nested
	}
	return make(map[string]interface{})
}

func getString(obj map[string]interface{}, key string) string {
	if str, ok := obj[key].(string); ok {
		return str
	}
	return ""
}

func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}