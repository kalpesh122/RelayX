package capture

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/trace/token"
)

var (
	tracer = otel.Tracer("trace/capture")
	meter  = otel.Meter("trace/capture")
)

// FieldItem represents a captured field with tokenized value
type FieldItem struct {
	Path   string
	Tok16  []byte // 16-byte token
	Hash32 []byte // 32-byte hash for correlation
}

// AttemptInfo represents delivery attempt context
type AttemptInfo struct {
	ID             int64
	TenantID       string
	EventID        string
	SubscriptionID string
	EndpointID     string
	EventType      string
	DeliveredAt    time.Time
	BlockID        *int64
	ReceiptRef     map[string]interface{}
}

// CaptureConfig defines which fields to capture for lineage
type CaptureConfig struct {
	TenantID string
	Paths    []string // JSONPath expressions for fields to capture
}

// Store interface for lineage persistence
type Store interface {
	InsertLineage(ctx context.Context, attempt AttemptInfo, vendorID string, fields []FieldItem) error
}

// Capturer handles field extraction and tokenization
type Capturer struct {
	tokenizer     *token.Tokenizer
	
	// Metrics
	captureCounter   metric.Int64Counter
	captureDuration  metric.Int64Histogram
	fieldsExtracted  metric.Int64Counter
}

// New creates a new capturer with the given tokenizer
func New(tokenizer *token.Tokenizer) (*Capturer, error) {
	captureCounter, err := meter.Int64Counter(
		"trace_captures_total",
		metric.WithDescription("Total number of lineage captures"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create capture counter: %w", err)
	}

	captureDuration, err := meter.Int64Histogram(
		"trace_capture_duration_ms",
		metric.WithDescription("Capture duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create capture duration histogram: %w", err)
	}

	fieldsExtracted, err := meter.Int64Counter(
		"trace_fields_extracted_total",
		metric.WithDescription("Total number of fields extracted"),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create fields extracted counter: %w", err)
	}

	return &Capturer{
		tokenizer:       tokenizer,
		captureCounter:  captureCounter,
		captureDuration: captureDuration,
		fieldsExtracted: fieldsExtracted,
	}, nil
}

// CaptureAndInsert captures field lineage from a payload and inserts it
func (c *Capturer) CaptureAndInsert(ctx context.Context, store Store, config CaptureConfig, attempt AttemptInfo, vendorID string, payload map[string]interface{}) error {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "capture_and_insert")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", attempt.TenantID),
		attribute.String("event_id", attempt.EventID),
		attribute.String("vendor_id", vendorID),
		attribute.Int("path_count", len(config.Paths)),
	)

	// Extract fields based on configured paths
	fields, err := c.extractFields(ctx, config, payload)
	if err != nil {
		span.RecordError(err)
		return fmt.Errorf("failed to extract fields: %w", err)
	}

	// Insert lineage record
	if err := store.InsertLineage(ctx, attempt, vendorID, fields); err != nil {
		span.RecordError(err)
		return fmt.Errorf("failed to insert lineage: %w", err)
	}

	// Record metrics
	duration := time.Since(start)
	c.captureDuration.Record(ctx, duration.Milliseconds())
	c.captureCounter.Add(ctx, 1)
	c.fieldsExtracted.Add(ctx, int64(len(fields)))

	span.SetAttributes(
		attribute.Int("fields_captured", len(fields)),
		attribute.Int64("duration_ms", duration.Milliseconds()),
	)

	return nil
}

// extractFields extracts and tokenizes fields from payload based on paths
func (c *Capturer) extractFields(ctx context.Context, config CaptureConfig, payload map[string]interface{}) ([]FieldItem, error) {
	ctx, span := tracer.Start(ctx, "extract_fields")
	defer span.End()

	var fields []FieldItem

	for _, path := range config.Paths {
		value, found := c.getValueAtPath(payload, path)
		if !found {
			continue
		}

		// Convert to canonical string representation
		canonicalValue := token.Canonical(value)
		if canonicalValue == "" {
			continue
		}

		// Infer identity kind from path
		kind := token.InferKind(path)

		// Generate token
		tok, err := c.tokenizer.Tokenize(config.TenantID, kind, []byte(canonicalValue))
		if err != nil {
			span.RecordError(err)
			continue // Skip this field, don't fail entire capture
		}

		// Generate hash for correlation
		hash := token.Blake3Hash([]byte(canonicalValue))

		fields = append(fields, FieldItem{
			Path:   path,
			Tok16:  tok,
			Hash32: hash,
		})
	}

	span.SetAttributes(attribute.Int("extracted_fields", len(fields)))

	return fields, nil
}

// getValueAtPath extracts a value from a nested map using JSONPath-like syntax
func (c *Capturer) getValueAtPath(data map[string]interface{}, path string) (interface{}, bool) {
	// Handle root path
	if path == "" || path == "$" {
		return data, true
	}

	// Remove leading "$." if present
	if strings.HasPrefix(path, "$.") {
		path = path[2:]
	}

	// Split path into components
	parts := strings.Split(path, ".")
	current := interface{}(data)

	for _, part := range parts {
		// Handle array indices like [0]
		if strings.Contains(part, "[") && strings.Contains(part, "]") {
			fieldName, indexStr := c.parseArrayIndex(part)
			
			// Get the field
			if fieldName != "" {
				currentMap, ok := current.(map[string]interface{})
				if !ok {
					return nil, false
				}
				current = currentMap[fieldName]
			}
			
			// Get array element
			if indexStr != "" {
				arr, ok := current.([]interface{})
				if !ok {
					return nil, false
				}
				
				index, err := strconv.Atoi(indexStr)
				if err != nil || index < 0 || index >= len(arr) {
					return nil, false
				}
				
				current = arr[index]
				continue
			}
		}

		// Handle regular field access
		currentMap, ok := current.(map[string]interface{})
		if !ok {
			return nil, false
		}

		next, exists := currentMap[part]
		if !exists {
			return nil, false
		}

		current = next
	}

	return current, true
}

// parseArrayIndex parses field[index] syntax
func (c *Capturer) parseArrayIndex(part string) (fieldName, indexStr string) {
	bracketStart := strings.Index(part, "[")
	bracketEnd := strings.Index(part, "]")

	if bracketStart == -1 || bracketEnd == -1 || bracketEnd <= bracketStart {
		return part, ""
	}

	fieldName = part[:bracketStart]
	if bracketStart < bracketEnd-1 {
		indexStr = part[bracketStart+1 : bracketEnd]
	}

	return fieldName, indexStr
}

// DefaultPaths returns common field paths for lineage capture
func DefaultPaths() []string {
	return []string{
		"payload.user_id",
		"payload.customer_id",
		"payload.email",
		"payload.customer.email",
		"payload.user.email",
		"payload.customer.id",
		"payload.user.id",
		"payload.phone",
		"payload.customer.phone",
		"payload.user.phone",
		"user_id",
		"customer_id",
		"email",
		"phone",
	}
}

// FieldsToJSON converts fields to JSON for database storage
func FieldsToJSON(fields []FieldItem) ([]byte, error) {
	type fieldJSON struct {
		Path   string `json:"path"`
		Tok16  string `json:"tok_16"`
		Hash32 string `json:"hash_32"`
	}

	var jsonFields []fieldJSON
	for _, field := range fields {
		jsonFields = append(jsonFields, fieldJSON{
			Path:   field.Path,
			Tok16:  base64.StdEncoding.EncodeToString(field.Tok16),
			Hash32: base64.StdEncoding.EncodeToString(field.Hash32),
		})
	}

	return json.Marshal(jsonFields)
}