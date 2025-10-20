package token

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"golang.org/x/crypto/hkdf"
)

const (
	// TokenSize is the size of generated tokens in bytes
	TokenSize = 16
	
	// HKDFInfo is the context label for HKDF derivation
	HKDFInfo = "trace-v1"
)

// Tokenizer provides tenant-scoped tokenization for privacy-preserving lineage
type Tokenizer struct {
	rootKey []byte
}

// New creates a new tokenizer with the given root key
func New(rootKey []byte) *Tokenizer {
	return &Tokenizer{
		rootKey: rootKey,
	}
}

// NewFromSecret creates a tokenizer from a hex-encoded secret
func NewFromSecret(secret string) (*Tokenizer, error) {
	rootKey, err := base64.StdEncoding.DecodeString(secret)
	if err != nil {
		return nil, fmt.Errorf("failed to decode root key: %w", err)
	}
	
	if len(rootKey) < 32 {
		return nil, fmt.Errorf("root key must be at least 32 bytes")
	}
	
	return New(rootKey), nil
}

// Tokenize generates a deterministic 16-byte token for a given tenant, kind, and value
func (t *Tokenizer) Tokenize(tenantID, kind string, value []byte) ([]byte, error) {
	// Derive tenant-specific key using HKDF
	tenantKey, err := t.deriveTenantKey(tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to derive tenant key: %w", err)
	}
	
	// Create HMAC with tenant key and kind as additional context
	h := hmac.New(sha256.New, tenantKey)
	h.Write([]byte(kind))
	h.Write([]byte{0}) // separator
	h.Write(value)
	
	// Return first 16 bytes as token
	hash := h.Sum(nil)
	token := make([]byte, TokenSize)
	copy(token, hash[:TokenSize])
	
	return token, nil
}

// TokenizeString is a convenience method for string values
func (t *Tokenizer) TokenizeString(tenantID, kind, value string) ([]byte, error) {
	return t.Tokenize(tenantID, kind, []byte(value))
}

// MaybeTokenize tokenizes a value if it's not already a token
// If the value is already base64-encoded and 16 bytes, returns it as-is
func (t *Tokenizer) MaybeTokenize(tenantID, kind, value string) ([]byte, error) {
	// Try to decode as base64 token first
	if decoded, err := base64.StdEncoding.DecodeString(value); err == nil && len(decoded) == TokenSize {
		return decoded, nil
	}
	
	// Otherwise tokenize the raw value
	return t.TokenizeString(tenantID, kind, value)
}

// deriveTenantKey derives a tenant-specific key using HKDF
func (t *Tokenizer) deriveTenantKey(tenantID string) ([]byte, error) {
	// Use HKDF to derive a tenant-specific key
	salt := []byte("trace-tenant-salt")
	info := []byte(HKDFInfo + ":" + tenantID)
	
	hkdf := hkdf.New(sha256.New, t.rootKey, salt, info)
	
	tenantKey := make([]byte, 32) // 256-bit key
	_, err := hkdf.Read(tenantKey)
	if err != nil {
		return nil, fmt.Errorf("HKDF derivation failed: %w", err)
	}
	
	return tenantKey, nil
}

// InferKind attempts to infer the identity kind from a field path
func InferKind(path string) string {
	// Simple heuristics for common identity fields
	switch {
	case containsSubstring(path, "email"):
		return "email"
	case containsSubstring(path, "user_id") || containsSubstring(path, "userId"):
		return "user_id"
	case containsSubstring(path, "customer_id") || containsSubstring(path, "customerId"):
		return "customer_id"
	case containsSubstring(path, "phone"):
		return "phone"
	case containsSubstring(path, "id") && !containsSubstring(path, "order_id") && !containsSubstring(path, "product_id"):
		return "user_id"
	default:
		return "custom"
	}
}

// Canonical normalizes a value for consistent tokenization
func Canonical(value interface{}) string {
	switch v := value.(type) {
	case string:
		return v
	case int, int8, int16, int32, int64:
		return fmt.Sprintf("%d", v)
	case uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", v)
	case float32, float64:
		return fmt.Sprintf("%.6f", v)
	case bool:
		if v {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprintf("%v", v)
	}
}

// Blake3Hash computes a Blake3 hash of the value for correlation
func Blake3Hash(value []byte) []byte {
	// For now, use SHA256 as Blake3 is not in stdlib
	// In production, would use github.com/zeebo/blake3
	h := sha256.New()
	h.Write(value)
	return h.Sum(nil)
}

// Helper functions

func containsSubstring(s, substr string) bool {
	return len(s) >= len(substr) && 
		   (s == substr || 
		    (len(s) > len(substr) && s[len(s)-len(substr):] == substr) ||
		    containsInPath(s, substr))
}

func containsInPath(path, substr string) bool {
	// Check if substring appears as a complete path component
	for i := 0; i <= len(path)-len(substr); i++ {
		if path[i:i+len(substr)] == substr {
			// Check boundaries
			before := i == 0 || path[i-1] == '.' || path[i-1] == '_'
			after := i+len(substr) == len(path) || path[i+len(substr)] == '.' || path[i+len(substr)] == '_'
			if before && after {
				return true
			}
		}
	}
	return false
}