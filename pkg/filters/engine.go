package filters

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/relayx/pkg/types"
)

// Engine evaluates filter specifications against events
type Engine struct{}

// NewEngine creates a new filter engine
func NewEngine() *Engine {
	return &Engine{}
}

// Evaluate checks if an event matches the filter specification
func (e *Engine) Evaluate(event *types.Event, filter *types.FilterSpec) (bool, error) {
	if filter == nil {
		return true, nil // No filter means match all
	}

	// Parse event payload for path access
	var eventData map[string]interface{}
	if err := json.Unmarshal(event.Payload, &eventData); err != nil {
		return false, fmt.Errorf("failed to parse event payload: %w", err)
	}

	// Add top-level event fields to data for filtering
	enrichedData := map[string]interface{}{
		"id":          event.ID,
		"tenant_id":   event.TenantID,
		"type":        event.Type,
		"source":      event.Source,
		"payload":     eventData,
		"received_at": event.ReceivedAt.Format(time.RFC3339),
	}

	return e.evaluateSpec(enrichedData, filter)
}

// evaluateSpec evaluates a filter specification recursively
func (e *Engine) evaluateSpec(data map[string]interface{}, spec *types.FilterSpec) (bool, error) {
	// Handle NOT operator
	if spec.Not != nil {
		result, err := e.evaluateSpec(data, spec.Not)
		if err != nil {
			return false, err
		}
		return !result, nil
	}

	// Handle ALL operator (AND)
	if len(spec.All) > 0 {
		for _, condition := range spec.All {
			match, err := e.evaluateCondition(data, condition)
			if err != nil {
				return false, err
			}
			if !match {
				return false, nil // Short circuit on first false
			}
		}
		return true, nil
	}

	// Handle ANY operator (OR)
	if len(spec.Any) > 0 {
		for _, condition := range spec.Any {
			match, err := e.evaluateCondition(data, condition)
			if err != nil {
				return false, err
			}
			if match {
				return true, nil // Short circuit on first true
			}
		}
		return false, nil
	}

	// Empty spec matches all
	return true, nil
}

// evaluateCondition evaluates a single filter condition
func (e *Engine) evaluateCondition(data map[string]interface{}, condition types.FilterCondition) (bool, error) {
	// Extract value at path
	value, exists := e.getValueAtPath(data, condition.Path)
	if !exists {
		// Path doesn't exist, comparison is false
		return false, nil
	}

	// Perform comparison based on operator
	switch condition.Op {
	case "==":
		return e.compareEqual(value, condition.Value), nil
	case "!=":
		return !e.compareEqual(value, condition.Value), nil
	case "<":
		return e.compareLessThan(value, condition.Value)
	case "<=":
		return e.compareLessThanOrEqual(value, condition.Value)
	case ">":
		return e.compareGreaterThan(value, condition.Value)
	case ">=":
		return e.compareGreaterThanOrEqual(value, condition.Value)
	case "in":
		return e.compareIn(value, condition.Value)
	case "not_in":
		result, err := e.compareIn(value, condition.Value)
		return !result, err
	case "contains":
		return e.compareContains(value, condition.Value)
	case "starts_with":
		return e.compareStartsWith(value, condition.Value)
	case "ends_with":
		return e.compareEndsWith(value, condition.Value)
	default:
		return false, fmt.Errorf("unsupported operator: %s", condition.Op)
	}
}

// getValueAtPath extracts a value from nested map using dot notation
func (e *Engine) getValueAtPath(data map[string]interface{}, path string) (interface{}, bool) {
	parts := strings.Split(path, ".")
	current := data

	for i, part := range parts {
		value, exists := current[part]
		if !exists {
			return nil, false
		}

		// If this is the last part, return the value
		if i == len(parts)-1 {
			return value, true
		}

		// Try to continue traversal
		switch v := value.(type) {
		case map[string]interface{}:
			current = v
		case map[interface{}]interface{}:
			// Handle case where JSON unmarshaling creates map[interface{}]interface{}
			stringMap := make(map[string]interface{})
			for k, val := range v {
				if str, ok := k.(string); ok {
					stringMap[str] = val
				}
			}
			current = stringMap
		default:
			// Can't traverse further, path doesn't exist
			return nil, false
		}
	}

	return nil, false
}

// Comparison functions

func (e *Engine) compareEqual(a, b interface{}) bool {
	// Handle type conversions for comparison
	a = e.normalizeValue(a)
	b = e.normalizeValue(b)

	return reflect.DeepEqual(a, b)
}

func (e *Engine) compareLessThan(a, b interface{}) (bool, error) {
	return e.compareNumericOrTime(a, b, func(av, bv float64) bool { return av < bv })
}

func (e *Engine) compareLessThanOrEqual(a, b interface{}) (bool, error) {
	return e.compareNumericOrTime(a, b, func(av, bv float64) bool { return av <= bv })
}

func (e *Engine) compareGreaterThan(a, b interface{}) (bool, error) {
	return e.compareNumericOrTime(a, b, func(av, bv float64) bool { return av > bv })
}

func (e *Engine) compareGreaterThanOrEqual(a, b interface{}) (bool, error) {
	return e.compareNumericOrTime(a, b, func(av, bv float64) bool { return av >= bv })
}

func (e *Engine) compareIn(a, b interface{}) (bool, error) {
	// b should be an array/slice
	bVal := reflect.ValueOf(b)
	if bVal.Kind() != reflect.Slice && bVal.Kind() != reflect.Array {
		return false, fmt.Errorf("in operator requires array value")
	}

	a = e.normalizeValue(a)
	for i := 0; i < bVal.Len(); i++ {
		item := e.normalizeValue(bVal.Index(i).Interface())
		if reflect.DeepEqual(a, item) {
			return true, nil
		}
	}

	return false, nil
}

func (e *Engine) compareContains(a, b interface{}) (bool, error) {
	aStr, aOk := a.(string)
	bStr, bOk := b.(string)

	if !aOk || !bOk {
		return false, fmt.Errorf("contains operator requires string values")
	}

	return strings.Contains(aStr, bStr), nil
}

func (e *Engine) compareStartsWith(a, b interface{}) (bool, error) {
	aStr, aOk := a.(string)
	bStr, bOk := b.(string)

	if !aOk || !bOk {
		return false, fmt.Errorf("starts_with operator requires string values")
	}

	return strings.HasPrefix(aStr, bStr), nil
}

func (e *Engine) compareEndsWith(a, b interface{}) (bool, error) {
	aStr, aOk := a.(string)
	bStr, bOk := b.(string)

	if !aOk || !bOk {
		return false, fmt.Errorf("ends_with operator requires string values")
	}

	return strings.HasSuffix(aStr, bStr), nil
}

// compareNumericOrTime handles numeric and time comparisons
func (e *Engine) compareNumericOrTime(a, b interface{}, compareFn func(float64, float64) bool) (bool, error) {
	// Try numeric comparison first
	aNum, aErr := e.toFloat64(a)
	bNum, bErr := e.toFloat64(b)

	if aErr == nil && bErr == nil {
		return compareFn(aNum, bNum), nil
	}

	// Try time comparison
	aTime, aErr := e.parseTime(a)
	bTime, bErr := e.parseTime(b)

	if aErr == nil && bErr == nil {
		aUnix := float64(aTime.Unix())
		bUnix := float64(bTime.Unix())
		return compareFn(aUnix, bUnix), nil
	}

	return false, fmt.Errorf("comparison requires numeric or time values")
}

// normalizeValue normalizes values for consistent comparison
func (e *Engine) normalizeValue(v interface{}) interface{} {
	switch val := v.(type) {
	case json.Number:
		if f, err := val.Float64(); err == nil {
			return f
		}
		return val.String()
	default:
		return v
	}
}

// toFloat64 attempts to convert a value to float64
func (e *Engine) toFloat64(v interface{}) (float64, error) {
	switch val := v.(type) {
	case float64:
		return val, nil
	case float32:
		return float64(val), nil
	case int:
		return float64(val), nil
	case int64:
		return float64(val), nil
	case int32:
		return float64(val), nil
	case string:
		return strconv.ParseFloat(val, 64)
	case json.Number:
		return val.Float64()
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", v)
	}
}

// parseTime attempts to parse a value as time
func (e *Engine) parseTime(v interface{}) (time.Time, error) {
	switch val := v.(type) {
	case time.Time:
		return val, nil
	case string:
		// Try common time formats
		formats := []string{
			time.RFC3339,
			time.RFC3339Nano,
			"2006-01-02T15:04:05Z",
			"2006-01-02T15:04:05",
			"2006-01-02 15:04:05",
			"2006-01-02",
		}

		for _, format := range formats {
			if t, err := time.Parse(format, val); err == nil {
				return t, nil
			}
		}
		return time.Time{}, fmt.Errorf("unable to parse time: %s", val)
	default:
		return time.Time{}, fmt.Errorf("cannot convert %T to time", v)
	}
}

// ValidateFilterSpec validates a filter specification
func (e *Engine) ValidateFilterSpec(spec *types.FilterSpec) error {
	if spec == nil {
		return nil
	}

	// Check NOT
	if spec.Not != nil {
		if err := e.ValidateFilterSpec(spec.Not); err != nil {
			return fmt.Errorf("invalid NOT filter: %w", err)
		}
	}

	// Check ALL conditions
	for i, condition := range spec.All {
		if err := e.validateCondition(condition); err != nil {
			return fmt.Errorf("invalid ALL condition %d: %w", i, err)
		}
	}

	// Check ANY conditions
	for i, condition := range spec.Any {
		if err := e.validateCondition(condition); err != nil {
			return fmt.Errorf("invalid ANY condition %d: %w", i, err)
		}
	}

	return nil
}

func (e *Engine) validateCondition(condition types.FilterCondition) error {
	if condition.Path == "" {
		return fmt.Errorf("path is required")
	}

	if condition.Op == "" {
		return fmt.Errorf("operator is required")
	}

	validOps := []string{"==", "!=", "<", "<=", ">", ">=", "in", "not_in", "contains", "starts_with", "ends_with"}
	validOp := false
	for _, op := range validOps {
		if condition.Op == op {
			validOp = true
			break
		}
	}

	if !validOp {
		return fmt.Errorf("invalid operator: %s", condition.Op)
	}

	if condition.Value == nil {
		return fmt.Errorf("value is required")
	}

	// Validate specific operators
	switch condition.Op {
	case "in", "not_in":
		// Value should be an array
		if reflect.ValueOf(condition.Value).Kind() != reflect.Slice {
			return fmt.Errorf("%s operator requires array value", condition.Op)
		}
	}

	return nil
}
