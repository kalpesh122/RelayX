package validate

import (
	"context"
	"encoding/json"
	"fmt"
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
	tracer = otel.Tracer("contract/validate")
	meter  = otel.Meter("contract/validate")
)

// Validator handles JSON Schema validation with ContractGuard policies
type Validator struct {
	store         *store.Store
	schemaCache   *SchemaCache
	
	// Metrics
	validationCounter     metric.Int64Counter
	validationDuration    metric.Int64Histogram
	policyEvaluationTimer metric.Int64Histogram
}

// New creates a new validator instance
func New(store *store.Store) (*Validator, error) {
	validationCounter, err := meter.Int64Counter(
		"contract_validations_total",
		metric.WithDescription("Total number of contract validations"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validation counter")
	}

	validationDuration, err := meter.Int64Histogram(
		"contract_validation_duration_ms",
		metric.WithDescription("Contract validation duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create validation duration histogram")
	}

	policyEvaluationTimer, err := meter.Int64Histogram(
		"contract_policy_evaluation_duration_ms",
		metric.WithDescription("Policy evaluation duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create policy evaluation timer")
	}

	schemaCache, err := NewSchemaCache()
	if err != nil {
		return nil, errors.Wrap(err, "failed to create schema cache")
	}

	return &Validator{
		store:                 store,
		schemaCache:           schemaCache,
		validationCounter:     validationCounter,
		validationDuration:    validationDuration,
		policyEvaluationTimer: policyEvaluationTimer,
	}, nil
}

// ValidatePayload validates a payload against consumer contract
func (v *Validator) ValidatePayload(ctx context.Context, subscriptionID string, payload json.RawMessage) (*types.ValidationDecision, error) {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "validate_payload")
	defer span.End()

	span.SetAttributes(
		attribute.String("subscription_id", subscriptionID),
		attribute.Int("payload_size", len(payload)),
	)

	// Get active contract for subscription
	contract, err := v.store.GetActiveContract(ctx, subscriptionID)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to get active contract")
	}

	// Validate against schema
	result, err := v.validateAgainstSchema(ctx, contract, payload)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "schema validation failed")
	}

	// Make enforcement decision based on policy
	decision, err := v.makeDecision(ctx, contract, result, payload)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "policy decision failed")
	}

	// Record metrics
	duration := time.Since(start).Milliseconds()
	v.validationDuration.Record(ctx, duration)
	v.validationCounter.Add(ctx, 1, 
		metric.WithAttributes(
			attribute.String("mode", contract.Mode),
			attribute.String("action", decision.Action),
		),
	)

	span.SetAttributes(
		attribute.String("validation_action", decision.Action),
		attribute.Bool("schema_valid", result.Valid),
		attribute.Int("violation_count", len(result.Violations)),
	)

	return decision, nil
}

// validateAgainstSchema performs JSON Schema validation
func (v *Validator) validateAgainstSchema(ctx context.Context, contract *types.ActiveContract, payload json.RawMessage) (*types.ValidationResult, error) {
	ctx, span := tracer.Start(ctx, "validate_against_schema")
	defer span.End()

	// Get compiled schema from cache
	schema, err := v.schemaCache.GetCompiledSchema(ctx, contract.SubscriptionID, contract.ActiveSchemaVersion)
	if err != nil {
		// Cache miss - compile and cache schema
		schema, err = v.compileAndCacheSchema(ctx, contract)
		if err != nil {
			return nil, errors.Wrap(err, "failed to compile schema")
		}
	}

	// Validate payload
	var data interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		return &types.ValidationResult{
			Valid: false,
			Violations: []types.ValidationViolation{{
				Path:    "$",
				Message: "Invalid JSON",
				Rule:    "format",
				Value:   string(payload),
			}},
		}, nil
	}

	// Run validation
	validationErr := schema.Validate(data)
	if validationErr == nil {
		// Additional constraint validation
		if err := v.validateConstraints(ctx, contract, data); err != nil {
			return convertConstraintViolations(err), nil
		}
		return &types.ValidationResult{Valid: true}, nil
	}

	// Convert JSON Schema validation errors
	violations := convertValidationError(validationErr)
	
	span.SetAttributes(
		attribute.Int("violation_count", len(violations)),
		attribute.Bool("valid", false),
	)

	return &types.ValidationResult{
		Valid:      false,
		Violations: violations,
	}, nil
}

// compileAndCacheSchema compiles a schema and stores it in cache
func (v *Validator) compileAndCacheSchema(ctx context.Context, contract *types.ActiveContract) (*jsonschema.Schema, error) {
	// Get schema version from store
	schemaVersion, err := v.store.GetSchemaVersion(ctx, contract.SubscriptionID, contract.ActiveSchemaVersion)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get schema version")
	}

	// Compile schema
	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft2020_12

	if err := compiler.AddResource("schema.json", schemaVersion.JSON); err != nil {
		return nil, errors.Wrap(err, "failed to add schema resource")
	}

	schema, err := compiler.Compile("schema.json")
	if err != nil {
		return nil, errors.Wrap(err, "failed to compile schema")
	}

	// Cache compiled schema
	if err := v.schemaCache.SetCompiledSchema(ctx, contract.SubscriptionID, contract.ActiveSchemaVersion, schema); err != nil {
		// Non-fatal - continue without caching
		fmt.Printf("Warning: failed to cache schema: %v\n", err)
	}

	return schema, nil
}

// validateConstraints validates additional contract constraints
func (v *Validator) validateConstraints(ctx context.Context, contract *types.ActiveContract, data interface{}) error {
	var constraints types.Constraints
	if err := json.Unmarshal(contract.Constraints, &constraints); err != nil {
		return nil // Skip constraint validation if unmarshal fails
	}

	// Validate required fields
	for _, required := range constraints.Required {
		if !hasPath(data, required) {
			return fmt.Errorf("required field missing: %s", required)
		}
	}

	// Validate payload size
	if constraints.MaxBytes > 0 {
		if len(fmt.Sprintf("%v", data)) > constraints.MaxBytes {
			return fmt.Errorf("payload exceeds max size: %d bytes", constraints.MaxBytes)
		}
	}

	// Validate enum constraints
	for path, allowedValues := range constraints.Enums {
		value := getPath(data, path)
		if value != nil && !containsValue(allowedValues, value) {
			return fmt.Errorf("invalid enum value at %s: %v", path, value)
		}
	}

	return nil
}

// makeDecision determines enforcement action based on policy mode
func (v *Validator) makeDecision(ctx context.Context, contract *types.ActiveContract, result *types.ValidationResult, payload json.RawMessage) (*types.ValidationDecision, error) {
	start := time.Now()
	defer func() {
		duration := time.Since(start).Milliseconds()
		v.policyEvaluationTimer.Record(ctx, duration)
	}()

	if result.Valid {
		return &types.ValidationDecision{
			Action:  types.ActionOK,
			Payload: payload,
			Reason:  "Schema validation passed",
		}, nil
	}

	switch contract.Mode {
	case types.ModeEnforce:
		return &types.ValidationDecision{
			Action: types.ActionBlock,
			Payload: payload,
			Reason: fmt.Sprintf("Schema validation failed: %d violations", len(result.Violations)),
			Metadata: map[string]string{
				"violation_count": fmt.Sprintf("%d", len(result.Violations)),
			},
		}, nil

	case types.ModeWarn:
		return &types.ValidationDecision{
			Action: types.ActionWarn,
			Payload: payload,
			Reason: fmt.Sprintf("Schema validation warning: %d violations", len(result.Violations)),
			Metadata: map[string]string{
				"violation_count": fmt.Sprintf("%d", len(result.Violations)),
			},
		}, nil

	case types.ModeAutofix:
		// Apply transformation if map is configured
		if contract.MapID != nil {
			transformedPayload, err := v.applyVersionMap(ctx, *contract.MapID, payload)
			if err != nil {
				// Fall back to warning if transformation fails
				return &types.ValidationDecision{
					Action: types.ActionWarn,
					Payload: payload,
					Reason: fmt.Sprintf("Autofix failed, falling back to warn: %v", err),
				}, nil
			}
			
			return &types.ValidationDecision{
				Action: types.ActionAutofix,
				Payload: transformedPayload,
				Reason: "Payload auto-fixed using version map",
				Metadata: map[string]string{
					"map_id": *contract.MapID,
				},
			}, nil
		}
		
		// No map configured - fall back to warning
		return &types.ValidationDecision{
			Action: types.ActionWarn,
			Payload: payload,
			Reason: "No version map configured for autofix mode",
		}, nil

	case types.ModeShadow:
		// In shadow mode, always allow but queue for shadow delivery
		return &types.ValidationDecision{
			Action: types.ActionOK,
			Payload: payload,
			Reason: "Shadow mode - validation bypassed",
			Metadata: map[string]string{
				"shadow_endpoint": getStringOrEmpty(contract.ShadowEndpoint),
				"violations": fmt.Sprintf("%d", len(result.Violations)),
			},
		}, nil

	default:
		return nil, fmt.Errorf("unknown validation mode: %s", contract.Mode)
	}
}

// applyVersionMap applies version transformations to payload
func (v *Validator) applyVersionMap(ctx context.Context, mapID string, payload json.RawMessage) (json.RawMessage, error) {
	versionMap, err := v.store.GetVersionMap(ctx, mapID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get version map")
	}

	var mapSpec types.MapSpec
	if err := json.Unmarshal(versionMap.MapJSON, &mapSpec); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal map spec")
	}

	var data interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		return nil, errors.Wrap(err, "failed to unmarshal payload")
	}

	// Apply transformations
	transformed := v.applyTransformations(data, mapSpec)

	// Marshal back to JSON
	result, err := json.Marshal(transformed)
	if err != nil {
		return nil, errors.Wrap(err, "failed to marshal transformed payload")
	}

	return result, nil
}

// applyTransformations applies map transformations to data
func (v *Validator) applyTransformations(data interface{}, mapSpec types.MapSpec) interface{} {
	dataMap, ok := data.(map[string]interface{})
	if !ok {
		return data // Can't transform non-object
	}

	result := make(map[string]interface{})
	
	// Copy all existing fields
	for k, v := range dataMap {
		result[k] = v
	}

	// Apply renames
	for oldPath, newPath := range mapSpec.Rename {
		if value := getPath(result, oldPath); value != nil {
			setPath(result, newPath, value)
			deletePath(result, oldPath)
		}
	}

	// Apply defaults
	for path, defaultValue := range mapSpec.Defaults {
		if getPath(result, path) == nil {
			setPath(result, path, defaultValue)
		}
	}

	// Apply coercions
	for path, targetType := range mapSpec.Coerce {
		if value := getPath(result, path); value != nil {
			coerced := coerceValue(value, targetType)
			setPath(result, path, coerced)
		}
	}

	return result
}

// Helper functions

func convertValidationError(err error) []types.ValidationViolation {
	if validationErr, ok := err.(*jsonschema.ValidationError); ok {
		var violations []types.ValidationViolation
		
		violations = append(violations, types.ValidationViolation{
			Path:    validationErr.InstanceLocation,
			Message: validationErr.Message,
			Rule:    validationErr.KeywordLocation,
		})

		// Add causes
		for _, cause := range validationErr.Causes {
			violations = append(violations, convertValidationError(cause)...)
		}
		
		return violations
	}
	
	return []types.ValidationViolation{{
		Path:    "$",
		Message: err.Error(),
		Rule:    "unknown",
	}}
}

func convertConstraintViolations(err error) *types.ValidationResult {
	return &types.ValidationResult{
		Valid: false,
		Violations: []types.ValidationViolation{{
			Path:    "$",
			Message: err.Error(),
			Rule:    "constraint",
		}},
	}
}

func hasPath(data interface{}, path string) bool {
	return getPath(data, path) != nil
}

func getPath(data interface{}, path string) interface{} {
	if path == "$" || path == "" {
		return data
	}
	
	current := data
	// Simple path traversal - in production would use JSONPath library
	if dataMap, ok := current.(map[string]interface{}); ok {
		return dataMap[path]
	}
	return nil
}

func setPath(data interface{}, path string, value interface{}) {
	if dataMap, ok := data.(map[string]interface{}); ok {
		dataMap[path] = value
	}
}

func deletePath(data interface{}, path string) {
	if dataMap, ok := data.(map[string]interface{}); ok {
		delete(dataMap, path)
	}
}

func containsValue(slice []interface{}, value interface{}) bool {
	for _, item := range slice {
		if item == value {
			return true
		}
	}
	return false
}

func coerceValue(value interface{}, targetType string) interface{} {
	switch targetType {
	case "string":
		return fmt.Sprintf("%v", value)
	case "int":
		if s, ok := value.(string); ok {
			if i, err := json.Number(s).Int64(); err == nil {
				return int(i)
			}
		}
	case "float":
		if s, ok := value.(string); ok {
			if f, err := json.Number(s).Float64(); err == nil {
				return f
			}
		}
	}
	return value
}

func getStringOrEmpty(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}