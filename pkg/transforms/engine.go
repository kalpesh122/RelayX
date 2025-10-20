package transforms

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/relayx/pkg/types"
)

// Engine applies transformations to events
type Engine struct{}

// NewEngine creates a new transform engine
func NewEngine() *Engine {
	return &Engine{}
}

// Transform applies transformation spec to an event
func (e *Engine) Transform(event *types.Event, transform *types.TransformSpec) (*types.Event, error) {
	if transform == nil {
		return event, nil // No transform, return as-is
	}

	// Parse original payload
	var originalData map[string]interface{}
	if err := json.Unmarshal(event.Payload, &originalData); err != nil {
		return nil, fmt.Errorf("failed to parse event payload: %w", err)
	}

	// Create enriched data with top-level fields for transformation
	enrichedData := map[string]interface{}{
		"id":          event.ID,
		"tenant_id":   event.TenantID,
		"type":        event.Type,
		"source":      event.Source,
		"payload":     originalData,
		"received_at": event.ReceivedAt.Format(time.RFC3339),
	}

	// Apply transformations
	transformedData, err := e.applyTransformations(enrichedData, transform)
	if err != nil {
		return nil, fmt.Errorf("transformation failed: %w", err)
	}

	// Create new event with transformed payload
	transformedEvent := *event // Copy original event
	transformedPayload, err := json.Marshal(transformedData)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal transformed data: %w", err)
	}

	transformedEvent.Payload = transformedPayload
	return &transformedEvent, nil
}

// applyTransformations applies the transformation operations
func (e *Engine) applyTransformations(data map[string]interface{}, transform *types.TransformSpec) (map[string]interface{}, error) {
	result := make(map[string]interface{})

	// Step 1: Pick fields (if specified)
	if len(transform.Pick) > 0 {
		for _, path := range transform.Pick {
			value, exists := e.getValueAtPath(data, path)
			if exists {
				e.setValueAtPath(result, path, value)
			}
		}
	} else {
		// If no pick specified, copy all data
		result = e.deepCopyMap(data)
	}

	// Step 2: Apply renames
	if len(transform.Rename) > 0 {
		for oldPath, newPath := range transform.Rename {
			value, exists := e.getValueAtPath(result, oldPath)
			if exists {
				// Remove old path
				e.deleteValueAtPath(result, oldPath)
				// Set value at new path
				e.setValueAtPath(result, newPath, value)
			}
		}
	}

	return result, nil
}

// getValueAtPath extracts a value using dot notation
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
			// Convert to string keys
			stringMap := make(map[string]interface{})
			for k, val := range v {
				if str, ok := k.(string); ok {
					stringMap[str] = val
				}
			}
			current = stringMap
		default:
			// Can't traverse further
			return nil, false
		}
	}

	return nil, false
}

// setValueAtPath sets a value using dot notation, creating nested maps as needed
func (e *Engine) setValueAtPath(data map[string]interface{}, path string, value interface{}) {
	parts := strings.Split(path, ".")
	current := data

	for i, part := range parts {
		if i == len(parts)-1 {
			// Last part, set the value
			current[part] = value
		} else {
			// Navigate or create intermediate maps
			if next, exists := current[part]; exists {
				if nextMap, ok := next.(map[string]interface{}); ok {
					current = nextMap
				} else {
					// Replace with new map
					newMap := make(map[string]interface{})
					current[part] = newMap
					current = newMap
				}
			} else {
				// Create new map
				newMap := make(map[string]interface{})
				current[part] = newMap
				current = newMap
			}
		}
	}
}

// deleteValueAtPath removes a value at the specified path
func (e *Engine) deleteValueAtPath(data map[string]interface{}, path string) {
	parts := strings.Split(path, ".")
	if len(parts) == 1 {
		delete(data, parts[0])
		return
	}

	// Navigate to parent
	current := data
	for i := 0; i < len(parts)-1; i++ {
		value, exists := current[parts[i]]
		if !exists {
			return
		}

		if nextMap, ok := value.(map[string]interface{}); ok {
			current = nextMap
		} else {
			return
		}
	}

	// Delete from parent
	delete(current, parts[len(parts)-1])
}

// deepCopyMap creates a deep copy of a map
func (e *Engine) deepCopyMap(original map[string]interface{}) map[string]interface{} {
	copy := make(map[string]interface{})

	for k, v := range original {
		switch val := v.(type) {
		case map[string]interface{}:
			copy[k] = e.deepCopyMap(val)
		case []interface{}:
			copy[k] = e.deepCopySlice(val)
		default:
			copy[k] = v
		}
	}

	return copy
}

// deepCopySlice creates a deep copy of a slice
func (e *Engine) deepCopySlice(original []interface{}) []interface{} {
	copy := make([]interface{}, len(original))

	for i, v := range original {
		switch val := v.(type) {
		case map[string]interface{}:
			copy[i] = e.deepCopyMap(val)
		case []interface{}:
			copy[i] = e.deepCopySlice(val)
		default:
			copy[i] = v
		}
	}

	return copy
}

// ValidateTransformSpec validates a transformation specification
func (e *Engine) ValidateTransformSpec(spec *types.TransformSpec) error {
	if spec == nil {
		return nil
	}

	// Validate pick paths
	for i, path := range spec.Pick {
		if path == "" {
			return fmt.Errorf("pick path %d is empty", i)
		}
		if err := e.validatePath(path); err != nil {
			return fmt.Errorf("invalid pick path %d (%s): %w", i, path, err)
		}
	}

	// Validate rename paths
	for oldPath, newPath := range spec.Rename {
		if oldPath == "" {
			return fmt.Errorf("rename source path is empty")
		}
		if newPath == "" {
			return fmt.Errorf("rename target path is empty")
		}

		if err := e.validatePath(oldPath); err != nil {
			return fmt.Errorf("invalid rename source path (%s): %w", oldPath, err)
		}
		if err := e.validatePath(newPath); err != nil {
			return fmt.Errorf("invalid rename target path (%s): %w", newPath, err)
		}

		// Check for conflicts
		if oldPath == newPath {
			return fmt.Errorf("rename source and target paths are identical: %s", oldPath)
		}
	}

	// Check for pick/rename conflicts
	for _, newPath := range spec.Rename {
		// Check if oldPath is in pick list (valid)
		// Check if newPath conflicts with existing pick paths
		for _, pickPath := range spec.Pick {
			if e.pathsConflict(newPath, pickPath) {
				return fmt.Errorf("rename target path %s conflicts with pick path %s", newPath, pickPath)
			}
		}
	}

	return nil
}

// validatePath validates a single path
func (e *Engine) validatePath(path string) error {
	if path == "" {
		return fmt.Errorf("path is empty")
	}

	// Check for invalid characters
	if strings.Contains(path, "..") {
		return fmt.Errorf("path contains '..' which is not allowed")
	}

	// Check each part
	parts := strings.Split(path, ".")
	for i, part := range parts {
		if part == "" {
			return fmt.Errorf("path part %d is empty", i)
		}

		// Basic validation - could be enhanced
		if strings.ContainsAny(part, " \t\n\r") {
			return fmt.Errorf("path part %d contains whitespace: %s", i, part)
		}
	}

	return nil
}

// pathsConflict checks if two paths would conflict
func (e *Engine) pathsConflict(path1, path2 string) bool {
	if path1 == path2 {
		return true
	}

	// Check if one path is a prefix of another
	parts1 := strings.Split(path1, ".")
	parts2 := strings.Split(path2, ".")

	minLen := len(parts1)
	if len(parts2) < minLen {
		minLen = len(parts2)
	}

	for i := 0; i < minLen; i++ {
		if parts1[i] != parts2[i] {
			return false
		}
	}

	// One is a prefix of the other
	return true
}

// PreviewTransform shows what the transformation would produce without applying it
func (e *Engine) PreviewTransform(event *types.Event, transform *types.TransformSpec) (map[string]interface{}, error) {
	if transform == nil {
		var result map[string]interface{}
		if err := json.Unmarshal(event.Payload, &result); err != nil {
			return nil, fmt.Errorf("failed to parse payload: %w", err)
		}
		return result, nil
	}

	// Apply transformation and return the result data
	transformedEvent, err := e.Transform(event, transform)
	if err != nil {
		return nil, err
	}

	var result map[string]interface{}
	if err := json.Unmarshal(transformedEvent.Payload, &result); err != nil {
		return nil, fmt.Errorf("failed to parse transformed payload: %w", err)
	}

	return result, nil
}

// GetUsedPaths returns all paths that would be accessed by the transformation
func (e *Engine) GetUsedPaths(transform *types.TransformSpec) []string {
	if transform == nil {
		return nil
	}

	paths := make(map[string]bool)

	// Add pick paths
	for _, path := range transform.Pick {
		paths[path] = true
	}

	// Add rename source paths
	for oldPath := range transform.Rename {
		paths[oldPath] = true
	}

	// Convert to slice
	result := make([]string, 0, len(paths))
	for path := range paths {
		result = append(result, path)
	}

	return result
}
