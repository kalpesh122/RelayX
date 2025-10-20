package mapper

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/contract/types"
)

var (
	tracer = otel.Tracer("contract/map")
	meter  = otel.Meter("contract/map")
)

// Transformer handles payload transformations using version maps
type Transformer struct {
	// Metrics
	transformCounter  metric.Int64Counter
	transformDuration metric.Int64Histogram
	transformErrors   metric.Int64Counter
}

// TransformResult represents the result of a transformation
type TransformResult struct {
	Payload       json.RawMessage
	Applied       []string // List of transformations applied
	Errors        []string // Non-fatal transformation errors
	Modified      bool     // Whether payload was actually modified
}

// New creates a new transformer instance
func New() (*Transformer, error) {
	transformCounter, err := meter.Int64Counter(
		"contract_transformations_total",
		metric.WithDescription("Total number of payload transformations"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create transform counter")
	}

	transformDuration, err := meter.Int64Histogram(
		"contract_transformation_duration_ms",
		metric.WithDescription("Transformation duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create transform duration histogram")
	}

	transformErrors, err := meter.Int64Counter(
		"contract_transformation_errors_total",
		metric.WithDescription("Total number of transformation errors"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create transform errors counter")
	}

	return &Transformer{
		transformCounter:  transformCounter,
		transformDuration: transformDuration,
		transformErrors:   transformErrors,
	}, nil
}

// Transform applies version map transformations to a payload
func (t *Transformer) Transform(ctx context.Context, payload json.RawMessage, mapSpec types.MapSpec) (*TransformResult, error) {
	ctx, span := tracer.Start(ctx, "transform_payload")
	defer span.End()

	span.SetAttributes(
		attribute.Int("payload_size", len(payload)),
		attribute.Int("rename_count", len(mapSpec.Rename)),
		attribute.Int("defaults_count", len(mapSpec.Defaults)),
		attribute.Int("coerce_count", len(mapSpec.Coerce)),
	)

	// Parse payload
	var data interface{}
	if err := json.Unmarshal(payload, &data); err != nil {
		t.transformErrors.Add(ctx, 1)
		return nil, errors.Wrap(err, "failed to unmarshal payload")
	}

	result := &TransformResult{
		Applied:  make([]string, 0),
		Errors:   make([]string, 0),
		Modified: false,
	}

	// Apply transformations in order: rename -> defaults -> coerce
	if len(mapSpec.Rename) > 0 {
		if t.applyRenames(data, mapSpec.Rename, result) {
			result.Modified = true
		}
	}

	if len(mapSpec.Defaults) > 0 {
		if t.applyDefaults(data, mapSpec.Defaults, result) {
			result.Modified = true
		}
	}

	if len(mapSpec.Coerce) > 0 {
		if t.applyCoercions(data, mapSpec.Coerce, result) {
			result.Modified = true
		}
	}

	// Marshal back to JSON
	transformed, err := json.Marshal(data)
	if err != nil {
		t.transformErrors.Add(ctx, 1)
		return nil, errors.Wrap(err, "failed to marshal transformed payload")
	}

	result.Payload = transformed

	// Record metrics
	t.transformCounter.Add(ctx, 1, 
		metric.WithAttributes(
			attribute.Bool("modified", result.Modified),
			attribute.Int("applied_count", len(result.Applied)),
			attribute.Int("error_count", len(result.Errors)),
		),
	)

	span.SetAttributes(
		attribute.Bool("modified", result.Modified),
		attribute.Int("applied_count", len(result.Applied)),
		attribute.Int("error_count", len(result.Errors)),
	)

	return result, nil
}

// applyRenames applies field rename transformations
func (t *Transformer) applyRenames(data interface{}, renames map[string]string, result *TransformResult) bool {
	modified := false
	
	for oldPath, newPath := range renames {
		if value := t.getValueAtPath(data, oldPath); value != nil {
			if t.setValueAtPath(data, newPath, value) {
				t.deleteValueAtPath(data, oldPath)
				result.Applied = append(result.Applied, fmt.Sprintf("rename:%s->%s", oldPath, newPath))
				modified = true
			} else {
				result.Errors = append(result.Errors, fmt.Sprintf("failed to rename %s to %s", oldPath, newPath))
			}
		}
	}
	
	return modified
}

// applyDefaults applies default value transformations
func (t *Transformer) applyDefaults(data interface{}, defaults map[string]interface{}, result *TransformResult) bool {
	modified := false
	
	for path, defaultValue := range defaults {
		if t.getValueAtPath(data, path) == nil {
			if t.setValueAtPath(data, path, defaultValue) {
				result.Applied = append(result.Applied, fmt.Sprintf("default:%s=%v", path, defaultValue))
				modified = true
			} else {
				result.Errors = append(result.Errors, fmt.Sprintf("failed to set default for %s", path))
			}
		}
	}
	
	return modified
}

// applyCoercions applies type coercion transformations
func (t *Transformer) applyCoercions(data interface{}, coercions map[string]string, result *TransformResult) bool {
	modified := false
	
	for path, targetType := range coercions {
		if value := t.getValueAtPath(data, path); value != nil {
			if coerced, changed := t.coerceValue(value, targetType); changed {
				if t.setValueAtPath(data, path, coerced) {
					result.Applied = append(result.Applied, fmt.Sprintf("coerce:%s->%s", path, targetType))
					modified = true
				}
			}
		}
	}
	
	return modified
}

// getValueAtPath retrieves a value using JSONPath-like syntax
func (t *Transformer) getValueAtPath(data interface{}, path string) interface{} {
	if path == "" || path == "$" {
		return data
	}
	
	// Split path by dots, handling array indices
	parts := t.splitPath(path)
	current := data
	
	for _, part := range parts {
		switch typedCurrent := current.(type) {
		case map[string]interface{}:
			var ok bool
			current, ok = typedCurrent[part]
			if !ok {
				return nil
			}
		case []interface{}:
			if index, err := strconv.Atoi(part); err == nil && index >= 0 && index < len(typedCurrent) {
				current = typedCurrent[index]
			} else {
				return nil
			}
		default:
			return nil
		}
	}
	
	return current
}

// setValueAtPath sets a value using JSONPath-like syntax
func (t *Transformer) setValueAtPath(data interface{}, path string, value interface{}) bool {
	if path == "" || path == "$" {
		return false // Cannot replace root
	}
	
	parts := t.splitPath(path)
	if len(parts) == 0 {
		return false
	}
	
	// Navigate to parent
	current := data
	for i := 0; i < len(parts)-1; i++ {
		part := parts[i]
		
		switch typedCurrent := current.(type) {
		case map[string]interface{}:
			if next, exists := typedCurrent[part]; exists {
				current = next
			} else {
				// Create intermediate object
				newObj := make(map[string]interface{})
				typedCurrent[part] = newObj
				current = newObj
			}
		case []interface{}:
			if index, err := strconv.Atoi(part); err == nil && index >= 0 && index < len(typedCurrent) {
				current = typedCurrent[index]
			} else {
				return false
			}
		default:
			return false
		}
	}
	
	// Set final value
	lastPart := parts[len(parts)-1]
	switch typedCurrent := current.(type) {
	case map[string]interface{}:
		typedCurrent[lastPart] = value
		return true
	case []interface{}:
		if index, err := strconv.Atoi(lastPart); err == nil && index >= 0 && index < len(typedCurrent) {
			typedCurrent[index] = value
			return true
		}
	}
	
	return false
}

// deleteValueAtPath removes a value using JSONPath-like syntax
func (t *Transformer) deleteValueAtPath(data interface{}, path string) bool {
	if path == "" || path == "$" {
		return false
	}
	
	parts := t.splitPath(path)
	if len(parts) == 0 {
		return false
	}
	
	// Navigate to parent
	current := data
	for i := 0; i < len(parts)-1; i++ {
		part := parts[i]
		
		switch typedCurrent := current.(type) {
		case map[string]interface{}:
			if next, exists := typedCurrent[part]; exists {
				current = next
			} else {
				return false
			}
		case []interface{}:
			if index, err := strconv.Atoi(part); err == nil && index >= 0 && index < len(typedCurrent) {
				current = typedCurrent[index]
			} else {
				return false
			}
		default:
			return false
		}
	}
	
	// Delete final value
	lastPart := parts[len(parts)-1]
	switch typedCurrent := current.(type) {
	case map[string]interface{}:
		delete(typedCurrent, lastPart)
		return true
	}
	
	return false
}

// splitPath splits a path string into parts
func (t *Transformer) splitPath(path string) []string {
	// Remove leading $ if present
	if strings.HasPrefix(path, "$.") {
		path = path[2:]
	} else if path == "$" {
		return []string{}
	}
	
	if path == "" {
		return []string{}
	}
	
	// Split by dots, but handle array indices like [0]
	parts := strings.Split(path, ".")
	result := make([]string, 0, len(parts))
	
	for _, part := range parts {
		// Handle array indices like field[0]
		if strings.Contains(part, "[") && strings.Contains(part, "]") {
			// Split field[0] into "field" and "0"
			bracketStart := strings.Index(part, "[")
			bracketEnd := strings.Index(part, "]")
			
			if bracketStart > 0 && bracketEnd > bracketStart {
				fieldName := part[:bracketStart]
				indexStr := part[bracketStart+1:bracketEnd]
				
				result = append(result, fieldName, indexStr)
				continue
			}
		}
		result = append(result, part)
	}
	
	return result
}

// coerceValue attempts to coerce a value to the target type
func (t *Transformer) coerceValue(value interface{}, targetType string) (interface{}, bool) {
	if value == nil {
		return nil, false
	}
	
	switch targetType {
	case "string":
		return t.coerceToString(value)
	case "int", "integer":
		return t.coerceToInt(value)
	case "float", "number":
		return t.coerceToFloat(value)
	case "bool", "boolean":
		return t.coerceToBool(value)
	case "array":
		return t.coerceToArray(value)
	case "object":
		return t.coerceToObject(value)
	default:
		return value, false
	}
}

func (t *Transformer) coerceToString(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case string:
		return v, false // Already string
	case int, int8, int16, int32, int64:
		return fmt.Sprintf("%v", v), true
	case uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%v", v), true
	case float32, float64:
		return fmt.Sprintf("%v", v), true
	case bool:
		return fmt.Sprintf("%v", v), true
	default:
		return fmt.Sprintf("%v", v), true
	}
}

func (t *Transformer) coerceToInt(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case int:
		return v, false
	case int8, int16, int32, int64:
		return int(reflect.ValueOf(v).Int()), true
	case uint, uint8, uint16, uint32, uint64:
		return int(reflect.ValueOf(v).Uint()), true
	case float32, float64:
		return int(reflect.ValueOf(v).Float()), true
	case string:
		if i, err := strconv.Atoi(v); err == nil {
			return i, true
		}
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return value, false
}

func (t *Transformer) coerceToFloat(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case float64:
		return v, false
	case float32:
		return float64(v), true
	case int, int8, int16, int32, int64:
		return float64(reflect.ValueOf(v).Int()), true
	case uint, uint8, uint16, uint32, uint64:
		return float64(reflect.ValueOf(v).Uint()), true
	case string:
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f, true
		}
	}
	return value, false
}

func (t *Transformer) coerceToBool(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case bool:
		return v, false
	case string:
		if b, err := strconv.ParseBool(v); err == nil {
			return b, true
		}
		// String coercion rules
		lower := strings.ToLower(v)
		if lower == "yes" || lower == "y" || lower == "1" {
			return true, true
		}
		if lower == "no" || lower == "n" || lower == "0" || lower == "" {
			return false, true
		}
	case int, int8, int16, int32, int64:
		return reflect.ValueOf(v).Int() != 0, true
	case uint, uint8, uint16, uint32, uint64:
		return reflect.ValueOf(v).Uint() != 0, true
	case float32, float64:
		return reflect.ValueOf(v).Float() != 0.0, true
	}
	return value, false
}

func (t *Transformer) coerceToArray(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case []interface{}:
		return v, false
	case string:
		// Split string by commas
		return strings.Split(v, ","), true
	default:
		// Wrap single value in array
		return []interface{}{v}, true
	}
}

func (t *Transformer) coerceToObject(value interface{}) (interface{}, bool) {
	switch v := value.(type) {
	case map[string]interface{}:
		return v, false
	case string:
		// Try to parse as JSON
		var obj map[string]interface{}
		if err := json.Unmarshal([]byte(v), &obj); err == nil {
			return obj, true
		}
	}
	return value, false
}