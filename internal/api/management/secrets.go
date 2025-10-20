package management

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/pkg/crypto"
	"github.com/relayx/pkg/types"
)

// SecretsHandler handles webhook secret management and rotation
type SecretsHandler struct {
	db *pg.DB
}

// NewSecretsHandler creates a new secrets handler
func NewSecretsHandler(db *pg.DB) *SecretsHandler {
	return &SecretsHandler{
		db: db,
	}
}

// RegisterRoutes registers secret management routes
func (sh *SecretsHandler) RegisterRoutes(router gin.IRouter) {
	secrets := router.Group("/secrets")
	{
		secrets.POST("/endpoints/:endpoint_id/rotate", sh.RotateEndpointSecret)
		secrets.GET("/endpoints/:endpoint_id/versions", sh.ListSecretVersions)
		secrets.POST("/endpoints/:endpoint_id/versions/:version/activate", sh.ActivateSecretVersion)
		secrets.DELETE("/endpoints/:endpoint_id/versions/:version", sh.DeleteSecretVersion)
		secrets.GET("/endpoints/:endpoint_id/current", sh.GetCurrentSecret)
	}
}

// RotateEndpointSecret rotates the webhook signing secret for an endpoint
func (sh *SecretsHandler) RotateEndpointSecret(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")
	logger := observability.GetLogger(c.Request.Context())

	var req RotateSecretRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		req.Description = "Rotated via API"
	}

	// Verify endpoint exists and belongs to tenant
	exists, err := sh.endpointExists(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify endpoint"})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	// Begin transaction
	tx, err := sh.db.Pool().Begin(c.Request.Context())
	if err != nil {
		logger.Error("Failed to begin transaction", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to rotate secret"})
		return
	}
	defer tx.Rollback(c.Request.Context())

	// Deactivate current active secret
	_, err = tx.Exec(c.Request.Context(),
		"UPDATE secret_versions SET status = 'inactive', updated_at = $1 WHERE endpoint_id = $2 AND status = 'active'",
		time.Now(), endpointID)
	if err != nil {
		logger.Error("Failed to deactivate current secret", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to rotate secret"})
		return
	}

	// Get next version number
	nextVersion := sh.getNextVersion(c.Request.Context(), endpointID)

	// Generate new secret
	webhookSecret, err := crypto.GenerateWebhookSecret(nextVersion)
	if err != nil {
		logger.Error("Failed to generate secret", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to generate secret"})
		return
	}
	newSecret := webhookSecret.Secret

	// Create new secret version
	newVersion := &SecretVersion{
		ID:          types.NewSecretVersionID(),
		EndpointID:  endpointID,
		Version:     nextVersion,
		SecretValue: newSecret,
		Description: req.Description,
		Status:      "active",
		CreatedAt:   time.Now(),
		UpdatedAt:   time.Now(),
	}

	insertQuery := `
		INSERT INTO secret_versions (id, endpoint_id, version, secret_value, description, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`

	_, err = tx.Exec(c.Request.Context(), insertQuery,
		newVersion.ID, newVersion.EndpointID, newVersion.Version, newVersion.SecretValue,
		newVersion.Description, newVersion.Status, newVersion.CreatedAt, newVersion.UpdatedAt)

	if err != nil {
		logger.Error("Failed to insert new secret version", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to rotate secret"})
		return
	}

	// Commit transaction
	if err := tx.Commit(c.Request.Context()); err != nil {
		logger.Error("Failed to commit secret rotation", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to rotate secret"})
		return
	}

	logger.Info("Endpoint secret rotated",
		"endpoint_id", endpointID,
		"new_version", newVersion.Version)

	response := SecretVersionResponse{
		ID:          newVersion.ID,
		Version:     newVersion.Version,
		Description: newVersion.Description,
		Status:      newVersion.Status,
		CreatedAt:   newVersion.CreatedAt,
		UpdatedAt:   newVersion.UpdatedAt,
	}

	c.JSON(http.StatusCreated, response)
}

// ListSecretVersions lists all secret versions for an endpoint
func (sh *SecretsHandler) ListSecretVersions(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")

	// Verify endpoint exists and belongs to tenant
	exists, err := sh.endpointExists(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify endpoint"})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	// Get secret versions (without secret values)
	query := `
		SELECT id, endpoint_id, version, description, status, created_at, updated_at
		FROM secret_versions
		WHERE endpoint_id = $1
		ORDER BY version DESC
	`

	rows, err := sh.db.Pool().Query(c.Request.Context(), query, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list secret versions"})
		return
	}
	defer rows.Close()

	var versions []SecretVersionResponse
	for rows.Next() {
		var version SecretVersionResponse
		err := rows.Scan(
			&version.ID, &version.EndpointID, &version.Version,
			&version.Description, &version.Status,
			&version.CreatedAt, &version.UpdatedAt,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan secret version"})
			return
		}
		versions = append(versions, version)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating secret versions"})
		return
	}

	response := ListSecretVersionsResponse{
		EndpointID: endpointID,
		Versions:   versions,
	}

	c.JSON(http.StatusOK, response)
}

// ActivateSecretVersion activates a specific secret version
func (sh *SecretsHandler) ActivateSecretVersion(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")
	version := c.Param("version")
	logger := observability.GetLogger(c.Request.Context())

	// Verify endpoint exists and belongs to tenant
	exists, err := sh.endpointExists(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify endpoint"})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	// Begin transaction
	tx, err := sh.db.Pool().Begin(c.Request.Context())
	if err != nil {
		logger.Error("Failed to begin transaction", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to activate secret version"})
		return
	}
	defer tx.Rollback(c.Request.Context())

	// Check if the version exists
	var versionExists bool
	err = tx.QueryRow(c.Request.Context(),
		"SELECT EXISTS(SELECT 1 FROM secret_versions WHERE endpoint_id = $1 AND version = $2)",
		endpointID, version).Scan(&versionExists)

	if err != nil || !versionExists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Secret version not found"})
		return
	}

	// Deactivate all versions for this endpoint
	_, err = tx.Exec(c.Request.Context(),
		"UPDATE secret_versions SET status = 'inactive', updated_at = $1 WHERE endpoint_id = $2",
		time.Now(), endpointID)
	if err != nil {
		logger.Error("Failed to deactivate secret versions", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to activate secret version"})
		return
	}

	// Activate the specified version
	result, err := tx.Exec(c.Request.Context(),
		"UPDATE secret_versions SET status = 'active', updated_at = $1 WHERE endpoint_id = $2 AND version = $3",
		time.Now(), endpointID, version)

	if err != nil {
		logger.Error("Failed to activate secret version", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to activate secret version"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Secret version not found"})
		return
	}

	// Commit transaction
	if err := tx.Commit(c.Request.Context()); err != nil {
		logger.Error("Failed to commit secret version activation", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to activate secret version"})
		return
	}

	logger.Info("Secret version activated",
		"endpoint_id", endpointID,
		"version", version)

	c.JSON(http.StatusOK, gin.H{"message": "Secret version activated"})
}

// DeleteSecretVersion deletes a specific secret version (cannot delete active version)
func (sh *SecretsHandler) DeleteSecretVersion(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")
	version := c.Param("version")
	logger := observability.GetLogger(c.Request.Context())

	// Verify endpoint exists and belongs to tenant
	exists, err := sh.endpointExists(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify endpoint"})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	// Check if this is the active version
	var isActive bool
	err = sh.db.Pool().QueryRow(c.Request.Context(),
		"SELECT status = 'active' FROM secret_versions WHERE endpoint_id = $1 AND version = $2",
		endpointID, version).Scan(&isActive)

	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Secret version not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check secret version"})
		return
	}

	if isActive {
		c.JSON(http.StatusConflict, gin.H{"error": "Cannot delete active secret version"})
		return
	}

	// Delete the secret version
	result, err := sh.db.Pool().Exec(c.Request.Context(),
		"DELETE FROM secret_versions WHERE endpoint_id = $1 AND version = $2",
		endpointID, version)

	if err != nil {
		logger.Error("Failed to delete secret version", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete secret version"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Secret version not found"})
		return
	}

	logger.Info("Secret version deleted",
		"endpoint_id", endpointID,
		"version", version)

	c.JSON(http.StatusNoContent, nil)
}

// GetCurrentSecret retrieves the current active secret (masked)
func (sh *SecretsHandler) GetCurrentSecret(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")

	// Verify endpoint exists and belongs to tenant
	exists, err := sh.endpointExists(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify endpoint"})
		return
	}
	if !exists {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	// Get current active secret
	query := `
		SELECT id, endpoint_id, version, secret_value, description, status, created_at, updated_at
		FROM secret_versions
		WHERE endpoint_id = $1 AND status = 'active'
	`

	var secret SecretVersion
	err = sh.db.Pool().QueryRow(c.Request.Context(), query, endpointID).Scan(
		&secret.ID, &secret.EndpointID, &secret.Version, &secret.SecretValue,
		&secret.Description, &secret.Status, &secret.CreatedAt, &secret.UpdatedAt,
	)

	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "No active secret found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get current secret"})
		return
	}

	// Return masked secret
	response := CurrentSecretResponse{
		ID:           secret.ID,
		EndpointID:   secret.EndpointID,
		Version:      secret.Version,
		SecretPrefix: string(secret.SecretValue[:8]) + "***", // Show first 8 characters
		Description:  secret.Description,
		Status:       secret.Status,
		CreatedAt:    secret.CreatedAt,
		UpdatedAt:    secret.UpdatedAt,
	}

	c.JSON(http.StatusOK, response)
}

// Helper methods

func (sh *SecretsHandler) endpointExists(ctx context.Context, tenantID, endpointID string) (bool, error) {
	var count int
	err := sh.db.Pool().QueryRow(ctx,
		"SELECT COUNT(*) FROM endpoints WHERE id = $1 AND tenant_id = $2",
		endpointID, tenantID).Scan(&count)

	return count > 0, err
}

func (sh *SecretsHandler) getNextVersion(ctx context.Context, endpointID string) int {
	var maxVersion int
	err := sh.db.Pool().QueryRow(ctx,
		"SELECT COALESCE(MAX(version), 0) FROM secret_versions WHERE endpoint_id = $1",
		endpointID).Scan(&maxVersion)

	if err != nil {
		return 1 // Start with version 1 if no versions exist
	}

	return maxVersion + 1
}

// SecretManagementService provides additional secret management functionality
type SecretManagementService struct {
	db *pg.DB
}

// NewSecretManagementService creates a new secret management service
func NewSecretManagementService(db *pg.DB) *SecretManagementService {
	return &SecretManagementService{db: db}
}

// GetActiveSecretForEndpoint retrieves the active secret for an endpoint (used by webhook client)
func (sms *SecretManagementService) GetActiveSecretForEndpoint(ctx context.Context, endpointID string) ([]byte, error) {
	query := `
		SELECT secret_value
		FROM secret_versions
		WHERE endpoint_id = $1 AND status = 'active'
	`

	var secretValue []byte
	err := sms.db.Pool().QueryRow(ctx, query, endpointID).Scan(&secretValue)
	if err != nil {
		return nil, fmt.Errorf("failed to get active secret for endpoint %s: %w", endpointID, err)
	}

	return secretValue, nil
}

// CleanupOldSecrets removes old inactive secret versions (keep last N versions)
func (sms *SecretManagementService) CleanupOldSecrets(ctx context.Context, keepVersions int) (int64, error) {
	if keepVersions <= 0 {
		keepVersions = 5 // Default to keeping 5 versions
	}

	// Delete old inactive versions, keeping the specified number of recent versions per endpoint
	query := `
		DELETE FROM secret_versions
		WHERE id IN (
			SELECT id FROM (
				SELECT id,
				       ROW_NUMBER() OVER (PARTITION BY endpoint_id ORDER BY version DESC) as rn
				FROM secret_versions
				WHERE status = 'inactive'
			) ranked
			WHERE ranked.rn > $1
		)
	`

	result, err := sms.db.Pool().Exec(ctx, query, keepVersions)
	if err != nil {
		return 0, fmt.Errorf("failed to cleanup old secrets: %w", err)
	}

	return result.RowsAffected(), nil
}

// GetSecretStats returns statistics about secret versions
func (sms *SecretManagementService) GetSecretStats(ctx context.Context, tenantID string) (*SecretStats, error) {
	query := `
		SELECT 
			COUNT(DISTINCT sv.endpoint_id) as endpoints_with_secrets,
			COUNT(*) as total_versions,
			COUNT(CASE WHEN sv.status = 'active' THEN 1 END) as active_versions,
			COUNT(CASE WHEN sv.status = 'inactive' THEN 1 END) as inactive_versions,
			MIN(sv.created_at) as oldest_secret,
			MAX(sv.created_at) as newest_secret
		FROM secret_versions sv
		JOIN endpoints e ON sv.endpoint_id = e.id
		WHERE e.tenant_id = $1
	`

	stats := &SecretStats{
		TenantID:    tenantID,
		GeneratedAt: time.Now(),
	}

	err := sms.db.Pool().QueryRow(ctx, query, tenantID).Scan(
		&stats.EndpointsWithSecrets,
		&stats.TotalVersions,
		&stats.ActiveVersions,
		&stats.InactiveVersions,
		&stats.OldestSecret,
		&stats.NewestSecret,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to get secret stats: %w", err)
	}

	return stats, nil
}

// Types

type SecretVersion struct {
	ID          string    `json:"id" db:"id"`
	EndpointID  string    `json:"endpoint_id" db:"endpoint_id"`
	Version     int       `json:"version" db:"version"`
	SecretValue []byte    `json:"-" db:"secret_value"` // Never expose in JSON
	Description string    `json:"description" db:"description"`
	Status      string    `json:"status" db:"status"` // active, inactive
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

// Request/Response types

type RotateSecretRequest struct {
	Description string `json:"description,omitempty"`
}

type SecretVersionResponse struct {
	ID          string    `json:"id"`
	EndpointID  string    `json:"endpoint_id,omitempty"`
	Version     int       `json:"version"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ListSecretVersionsResponse struct {
	EndpointID string                  `json:"endpoint_id"`
	Versions   []SecretVersionResponse `json:"versions"`
}

type CurrentSecretResponse struct {
	ID           string    `json:"id"`
	EndpointID   string    `json:"endpoint_id"`
	Version      int       `json:"version"`
	SecretPrefix string    `json:"secret_prefix"` // First few characters + ***
	Description  string    `json:"description"`
	Status       string    `json:"status"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type SecretStats struct {
	TenantID             string     `json:"tenant_id"`
	EndpointsWithSecrets int        `json:"endpoints_with_secrets"`
	TotalVersions        int        `json:"total_versions"`
	ActiveVersions       int        `json:"active_versions"`
	InactiveVersions     int        `json:"inactive_versions"`
	OldestSecret         *time.Time `json:"oldest_secret,omitempty"`
	NewestSecret         *time.Time `json:"newest_secret,omitempty"`
	GeneratedAt          time.Time  `json:"generated_at"`
}
