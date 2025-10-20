package auth

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/pkg/crypto"
	"github.com/relayx/pkg/types"
)

// Service handles authentication and authorization
type Service struct {
	db *pg.DB
}

// NewService creates a new auth service
func NewService(db *pg.DB) *Service {
	return &Service{
		db: db,
	}
}

// CreateAPIKey creates a new API key for a tenant
func (s *Service) CreateAPIKey(ctx context.Context, tenantID string, scopes []string, name string) (*types.APIKey, string, error) {
	// Generate API key
	apiKey, err := crypto.GenerateAPIKey("live") // Could be configurable
	if err != nil {
		return nil, "", fmt.Errorf("failed to generate API key: %w", err)
	}

	// Create API key record
	key := &types.APIKey{
		ID:         types.NewAPIKeyID(),
		TenantID:   tenantID,
		Prefix:     apiKey.Prefix,
		SecretHash: apiKey.Hash,
		Scopes:     scopes,
		Name:       name,
		CreatedAt:  time.Now(),
	}

	// Store in database
	query := `
		INSERT INTO api_keys (id, tenant_id, prefix, secret_hash, scopes, name, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err = s.db.Pool().Exec(ctx, query,
		key.ID, key.TenantID, key.Prefix, key.SecretHash, key.Scopes, key.Name, key.CreatedAt)
	if err != nil {
		return nil, "", fmt.Errorf("failed to store API key: %w", err)
	}

	return key, apiKey.Secret, nil
}

// ValidateAPIKey validates an API key and returns the associated key info
func (s *Service) ValidateAPIKey(ctx context.Context, secret string) (*types.APIKey, error) {
	// Validate format
	if err := crypto.ValidateAPIKeyFormat(secret); err != nil {
		return nil, fmt.Errorf("invalid API key format: %w", err)
	}

	// Extract prefix
	prefix := crypto.ExtractPrefixFromAPIKey(secret)
	if prefix == "" {
		return nil, fmt.Errorf("failed to extract prefix from API key")
	}

	// Find API key by prefix
	query := `
		SELECT id, tenant_id, prefix, secret_hash, scopes, name, created_at, last_used_at
		FROM api_keys 
		WHERE prefix = $1
	`

	var key types.APIKey
	err := s.db.Pool().QueryRow(ctx, query, prefix).Scan(
		&key.ID, &key.TenantID, &key.Prefix, &key.SecretHash,
		&key.Scopes, &key.Name, &key.CreatedAt, &key.LastUsedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("API key not found: %w", err)
	}

	// Verify secret
	valid, err := crypto.VerifyAPIKey(secret, key.SecretHash)
	if err != nil {
		return nil, fmt.Errorf("failed to verify API key: %w", err)
	}

	if !valid {
		return nil, fmt.Errorf("invalid API key")
	}

	// Update last used time
	go s.updateLastUsed(context.Background(), key.ID)

	return &key, nil
}

// updateLastUsed updates the last_used_at timestamp for an API key
func (s *Service) updateLastUsed(ctx context.Context, keyID string) {
	query := `UPDATE api_keys SET last_used_at = $1 WHERE id = $2`
	s.db.Pool().Exec(ctx, query, time.Now(), keyID)
}

// CheckScope checks if an API key has the required scope
func (s *Service) CheckScope(key *types.APIKey, requiredScope string) bool {
	return key.HasScope(requiredScope)
}

// RevokeAPIKey disables an API key
func (s *Service) RevokeAPIKey(ctx context.Context, tenantID, keyID string) error {
	query := `DELETE FROM api_keys WHERE id = $1 AND tenant_id = $2`
	result, err := s.db.Pool().Exec(ctx, query, keyID, tenantID)
	if err != nil {
		return fmt.Errorf("failed to revoke API key: %w", err)
	}

	if result.RowsAffected() == 0 {
		return fmt.Errorf("API key not found")
	}

	return nil
}

// ListAPIKeys returns all API keys for a tenant
func (s *Service) ListAPIKeys(ctx context.Context, tenantID string) ([]*types.APIKey, error) {
	query := `
		SELECT id, tenant_id, prefix, scopes, name, created_at, last_used_at
		FROM api_keys 
		WHERE tenant_id = $1
		ORDER BY created_at DESC
	`

	rows, err := s.db.Pool().Query(ctx, query, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to list API keys: %w", err)
	}
	defer rows.Close()

	var keys []*types.APIKey
	for rows.Next() {
		var key types.APIKey
		err := rows.Scan(
			&key.ID, &key.TenantID, &key.Prefix,
			&key.Scopes, &key.Name, &key.CreatedAt, &key.LastUsedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan API key: %w", err)
		}
		keys = append(keys, &key)
	}

	return keys, nil
}

// Context keys for storing auth info
type contextKey string

const (
	APIKeyContextKey contextKey = "api_key"
	TenantContextKey contextKey = "tenant_id"
)

// WithAPIKey adds API key to context
func WithAPIKey(ctx context.Context, key *types.APIKey) context.Context {
	ctx = context.WithValue(ctx, APIKeyContextKey, key)
	ctx = context.WithValue(ctx, TenantContextKey, key.TenantID)
	return ctx
}

// GetAPIKeyFromContext retrieves API key from context
func GetAPIKeyFromContext(ctx context.Context) (*types.APIKey, bool) {
	key, ok := ctx.Value(APIKeyContextKey).(*types.APIKey)
	return key, ok
}

// GetTenantIDFromContext retrieves tenant ID from context
func GetTenantIDFromContext(ctx context.Context) (string, bool) {
	tenantID, ok := ctx.Value(TenantContextKey).(string)
	return tenantID, ok
}

// RequireTenant ensures the request is for a specific tenant
func RequireTenant(ctx context.Context, tenantID string) error {
	contextTenantID, ok := GetTenantIDFromContext(ctx)
	if !ok {
		return fmt.Errorf("no tenant in context")
	}

	if contextTenantID != tenantID {
		return fmt.Errorf("access denied: tenant mismatch")
	}

	return nil
}

// ExtractAPIKeyFromHeader extracts API key from Authorization header
func ExtractAPIKeyFromHeader(authHeader string) (string, error) {
	if authHeader == "" {
		return "", fmt.Errorf("no authorization header")
	}

	// Support both "Bearer <key>" and "X-API-Key: <key>" formats
	if strings.HasPrefix(authHeader, "Bearer ") {
		return strings.TrimPrefix(authHeader, "Bearer "), nil
	}

	// Direct API key
	return authHeader, nil
}

// Predefined scopes
const (
	ScopeEventsWrite         = "events:write"
	ScopeEventsRead          = "events:read"
	ScopeDeliveriesRead      = "deliveries:read"
	ScopeDeliveriesWrite     = "deliveries:write"
	ScopeEndpointsManage     = "endpoints:manage"
	ScopeSubscriptionsManage = "subscriptions:manage"
	ScopeAPIKeysManage       = "apikeys:manage"
	ScopeStreamRead          = "stream:read"
	ScopeAll                 = "*"
)

// ValidateScopes validates that all provided scopes are recognized
func ValidateScopes(scopes []string) error {
	validScopes := map[string]bool{
		ScopeEventsWrite:         true,
		ScopeEventsRead:          true,
		ScopeDeliveriesRead:      true,
		ScopeDeliveriesWrite:     true,
		ScopeEndpointsManage:     true,
		ScopeSubscriptionsManage: true,
		ScopeAPIKeysManage:       true,
		ScopeStreamRead:          true,
		ScopeAll:                 true,
	}

	for _, scope := range scopes {
		if !validScopes[scope] {
			return fmt.Errorf("invalid scope: %s", scope)
		}
	}

	return nil
}

// GetScopeDescription returns a human-readable description for a scope
func GetScopeDescription(scope string) string {
	descriptions := map[string]string{
		ScopeEventsWrite:         "Create and ingest events",
		ScopeEventsRead:          "Read events and event data",
		ScopeDeliveriesRead:      "Read delivery attempts and DLQ items",
		ScopeDeliveriesWrite:     "Replay deliveries and manage DLQ",
		ScopeEndpointsManage:     "Create, update, and delete webhook endpoints",
		ScopeSubscriptionsManage: "Create, update, and delete subscriptions",
		ScopeAPIKeysManage:       "Create, list, and revoke API keys",
		ScopeStreamRead:          "Connect to WebSocket streams",
		ScopeAll:                 "Full access to all resources",
	}

	if desc, ok := descriptions[scope]; ok {
		return desc
	}
	return scope
}
