package management

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/pkg/types"
)

// EndpointsHandler handles endpoint management operations
type EndpointsHandler struct {
	db *pg.DB
}

// NewEndpointsHandler creates a new endpoints handler
func NewEndpointsHandler(db *pg.DB) *EndpointsHandler {
	return &EndpointsHandler{
		db: db,
	}
}

// RegisterRoutes registers endpoint management routes
func (eh *EndpointsHandler) RegisterRoutes(router gin.IRouter) {
	endpoints := router.Group("/endpoints")
	{
		endpoints.POST("", eh.CreateEndpoint)
		endpoints.GET("", eh.ListEndpoints)
		endpoints.GET("/:id", eh.GetEndpoint)
		endpoints.PUT("/:id", eh.UpdateEndpoint)
		endpoints.DELETE("/:id", eh.DeleteEndpoint)
		endpoints.POST("/:id/test", eh.TestEndpoint)
		endpoints.GET("/:id/stats", eh.GetEndpointStats)
	}
}

// CreateEndpoint creates a new endpoint
func (eh *EndpointsHandler) CreateEndpoint(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	logger := observability.GetLogger(c.Request.Context())

	var req CreateEndpointRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body", "details": err.Error()})
		return
	}

	// Validate request
	if err := eh.validateCreateRequest(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Serialize auth config
	var authConfigJSON []byte
	var err error
	if req.AuthConfig != nil {
		authConfigJSON, err = json.Marshal(req.AuthConfig)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid auth config"})
			return
		}
	}

	// Serialize backoff config
	var backoffJSON []byte
	if req.Backoff != nil {
		backoffJSON, err = json.Marshal(req.Backoff)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid backoff config"})
			return
		}
	}

	// Create endpoint
	endpoint := &types.Endpoint{
		ID:          types.NewEndpointID(),
		TenantID:    tenantID,
		URL:         req.URL,
		AuthType:    req.AuthType,
		AuthConfig:  authConfigJSON,
		TimeoutS:    req.TimeoutS,
		Concurrency: req.Concurrency,
		Backoff:     &types.BackoffPolicy{}, // Placeholder for the struct
		Status:      "active",
		CreatedAt:   time.Now(),
	}

	query := `
		INSERT INTO endpoints (id, tenant_id, url, auth_type, auth_config, timeout_s, concurrency, backoff, status, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`

	_, err = eh.db.Pool().Exec(c.Request.Context(), query,
		endpoint.ID, endpoint.TenantID, endpoint.URL, endpoint.AuthType, endpoint.AuthConfig,
		endpoint.TimeoutS, endpoint.Concurrency, backoffJSON, endpoint.Status, endpoint.CreatedAt)

	if err != nil {
		logger.Error("Failed to create endpoint", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create endpoint"})
		return
	}

	logger.Info("Endpoint created", "endpoint_id", endpoint.ID, "url", endpoint.URL)

	response := eh.endpointToResponse(endpoint)
	c.JSON(http.StatusCreated, response)
}

// ListEndpoints lists endpoints for a tenant
func (eh *EndpointsHandler) ListEndpoints(c *gin.Context) {
	tenantID := c.GetString("tenant_id")

	// Parse query parameters
	limit := 50
	if limitStr := c.Query("limit"); limitStr != "" {
		if parsedLimit, err := strconv.Atoi(limitStr); err == nil && parsedLimit > 0 && parsedLimit <= 1000 {
			limit = parsedLimit
		}
	}

	offset := 0
	if offsetStr := c.Query("offset"); offsetStr != "" {
		if parsedOffset, err := strconv.Atoi(offsetStr); err == nil && parsedOffset >= 0 {
			offset = parsedOffset
		}
	}

	status := c.Query("status")

	// Build query
	baseQuery := `
		SELECT id, tenant_id, url, auth_type, auth_config, timeout_s, concurrency, backoff, status, created_at
		FROM endpoints
		WHERE tenant_id = $1
	`
	countQuery := `SELECT COUNT(*) FROM endpoints WHERE tenant_id = $1`

	args := []interface{}{tenantID}
	argIndex := 2

	if status != "" {
		baseQuery += " AND status = $" + strconv.Itoa(argIndex)
		countQuery += " AND status = $" + strconv.Itoa(argIndex)
		args = append(args, status)
		argIndex++
	}

	baseQuery += " ORDER BY created_at DESC LIMIT $" + strconv.Itoa(argIndex) + " OFFSET $" + strconv.Itoa(argIndex+1)
	args = append(args, limit, offset)

	// Get total count
	var totalCount int
	err := eh.db.Pool().QueryRow(c.Request.Context(), countQuery, args[:len(args)-2]...).Scan(&totalCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count endpoints"})
		return
	}

	// Get endpoints
	rows, err := eh.db.Pool().Query(c.Request.Context(), baseQuery, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list endpoints"})
		return
	}
	defer rows.Close()

	var endpoints []EndpointResponse
	for rows.Next() {
		endpoint := &types.Endpoint{}
		err := rows.Scan(
			&endpoint.ID, &endpoint.TenantID, &endpoint.URL, &endpoint.AuthType, &endpoint.AuthConfig,
			&endpoint.TimeoutS, &endpoint.Concurrency, &endpoint.Backoff, &endpoint.Status, &endpoint.CreatedAt,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan endpoint"})
			return
		}

		endpoints = append(endpoints, eh.endpointToResponse(endpoint))
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating endpoints"})
		return
	}

	response := ListEndpointsResponse{
		Endpoints:  endpoints,
		TotalCount: totalCount,
		Limit:      limit,
		Offset:     offset,
	}

	c.JSON(http.StatusOK, response)
}

// GetEndpoint retrieves a specific endpoint
func (eh *EndpointsHandler) GetEndpoint(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("id")

	endpoint, err := eh.getEndpointByID(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint"})
		return
	}

	response := eh.endpointToResponse(endpoint)
	c.JSON(http.StatusOK, response)
}

// UpdateEndpoint updates an existing endpoint
func (eh *EndpointsHandler) UpdateEndpoint(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	var req UpdateEndpointRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body", "details": err.Error()})
		return
	}

	// Check if endpoint exists
	_, err := eh.getEndpointByID(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint"})
		return
	}

	// Validate request
	if err := eh.validateUpdateRequest(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Build update query dynamically
	updates := []string{}
	args := []interface{}{}
	argIndex := 1

	if req.URL != nil {
		updates = append(updates, "url = $"+strconv.Itoa(argIndex))
		args = append(args, *req.URL)
		argIndex++
	}

	if req.AuthType != nil {
		updates = append(updates, "auth_type = $"+strconv.Itoa(argIndex))
		args = append(args, *req.AuthType)
		argIndex++
	}

	if req.AuthConfig != nil {
		authConfigJSON, err := json.Marshal(*req.AuthConfig)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid auth config"})
			return
		}
		updates = append(updates, "auth_config = $"+strconv.Itoa(argIndex))
		args = append(args, authConfigJSON)
		argIndex++
	}

	if req.TimeoutS != nil {
		updates = append(updates, "timeout_s = $"+strconv.Itoa(argIndex))
		args = append(args, *req.TimeoutS)
		argIndex++
	}

	if req.Concurrency != nil {
		updates = append(updates, "concurrency = $"+strconv.Itoa(argIndex))
		args = append(args, *req.Concurrency)
		argIndex++
	}

	if req.Backoff != nil {
		backoffJSON, err := json.Marshal(*req.Backoff)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid backoff config"})
			return
		}
		updates = append(updates, "backoff = $"+strconv.Itoa(argIndex))
		args = append(args, backoffJSON)
		argIndex++
	}

	if req.Status != nil {
		updates = append(updates, "status = $"+strconv.Itoa(argIndex))
		args = append(args, *req.Status)
		argIndex++
	}

	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No fields to update"})
		return
	}

	// Add WHERE clause arguments
	args = append(args, endpointID, tenantID)

	query := `UPDATE endpoints SET ` +
		strings.Join(updates, ", ") +
		` WHERE id = $` + strconv.Itoa(argIndex) + ` AND tenant_id = $` + strconv.Itoa(argIndex+1)

	_, err = eh.db.Pool().Exec(c.Request.Context(), query, args...)
	if err != nil {
		logger.Error("Failed to update endpoint", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update endpoint"})
		return
	}

	logger.Info("Endpoint updated", "endpoint_id", endpointID)

	// Return updated endpoint
	updatedEndpoint, _ := eh.getEndpointByID(c.Request.Context(), tenantID, endpointID)
	response := eh.endpointToResponse(updatedEndpoint)
	c.JSON(http.StatusOK, response)
}

// DeleteEndpoint deletes an endpoint
func (eh *EndpointsHandler) DeleteEndpoint(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	// Check if endpoint has active subscriptions
	var subscriptionCount int
	err := eh.db.Pool().QueryRow(c.Request.Context(),
		"SELECT COUNT(*) FROM subscriptions WHERE endpoint_id = $1 AND status = 'active'",
		endpointID).Scan(&subscriptionCount)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to check subscriptions"})
		return
	}

	if subscriptionCount > 0 {
		c.JSON(http.StatusConflict, gin.H{
			"error":                "Cannot delete endpoint with active subscriptions",
			"active_subscriptions": subscriptionCount,
		})
		return
	}

	// Delete endpoint
	result, err := eh.db.Pool().Exec(c.Request.Context(),
		"DELETE FROM endpoints WHERE id = $1 AND tenant_id = $2",
		endpointID, tenantID)

	if err != nil {
		logger.Error("Failed to delete endpoint", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete endpoint"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
		return
	}

	logger.Info("Endpoint deleted", "endpoint_id", endpointID)
	c.JSON(http.StatusNoContent, nil)
}

// TestEndpoint tests an endpoint connectivity
func (eh *EndpointsHandler) TestEndpoint(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("id")

	// Get endpoint
	_, err := eh.getEndpointByID(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint"})
		return
	}

	// TODO: Implement actual endpoint testing using the webhook client
	// For now, return a mock response
	testResult := EndpointTestResult{
		Success:    true,
		StatusCode: 200,
		Latency:    "45ms",
		Response:   "OK",
		TestedAt:   time.Now(),
	}

	c.JSON(http.StatusOK, testResult)
}

// GetEndpointStats returns endpoint statistics
func (eh *EndpointsHandler) GetEndpointStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("id")

	// Check if endpoint exists
	_, err := eh.getEndpointByID(c.Request.Context(), tenantID, endpointID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Endpoint not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint"})
		return
	}

	// Get stats from delivery_attempts table
	since := time.Now().Add(-24 * time.Hour) // Last 24 hours by default
	if sinceStr := c.Query("since"); sinceStr != "" {
		if parsedSince, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = parsedSince
		}
	}

	query := `
		SELECT 
			COUNT(*) as total_attempts,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms,
			COUNT(DISTINCT event_id) as unique_events
		FROM delivery_attempts
		WHERE endpoint_id = $1 AND created_at >= $2
	`

	stats := &EndpointStats{}
	err = eh.db.Pool().QueryRow(c.Request.Context(), query, endpointID, since).Scan(
		&stats.TotalAttempts,
		&stats.SuccessfulAttempts,
		&stats.FailedAttempts,
		&stats.AvgLatencyMs,
		&stats.UniqueEvents,
	)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint stats"})
		return
	}

	// Calculate derived metrics
	if stats.TotalAttempts > 0 {
		stats.SuccessRate = float64(stats.SuccessfulAttempts) / float64(stats.TotalAttempts) * 100
	}

	stats.EndpointID = endpointID
	stats.Since = since
	stats.GeneratedAt = time.Now()

	c.JSON(http.StatusOK, stats)
}

// Helper methods

func (eh *EndpointsHandler) getEndpointByID(ctx context.Context, tenantID, endpointID string) (*types.Endpoint, error) {
	query := `
		SELECT id, tenant_id, url, auth_type, auth_config, timeout_s, concurrency, backoff, status, created_at
		FROM endpoints
		WHERE id = $1 AND tenant_id = $2
	`

	// Use a temporary struct for database scanning
	type dbEndpoint struct {
		ID          string    `db:"id"`
		TenantID    string    `db:"tenant_id"`
		URL         string    `db:"url"`
		AuthType    string    `db:"auth_type"`
		AuthConfig  []byte    `db:"auth_config"`
		TimeoutS    int       `db:"timeout_s"`
		Concurrency int       `db:"concurrency"`
		Backoff     []byte    `db:"backoff"`
		Status      string    `db:"status"`
		CreatedAt   time.Time `db:"created_at"`
	}

	dbEndpointData := &dbEndpoint{}
	err := eh.db.Pool().QueryRow(ctx, query, endpointID, tenantID).Scan(
		&dbEndpointData.ID, &dbEndpointData.TenantID, &dbEndpointData.URL, &dbEndpointData.AuthType, &dbEndpointData.AuthConfig,
		&dbEndpointData.TimeoutS, &dbEndpointData.Concurrency, &dbEndpointData.Backoff, &dbEndpointData.Status, &dbEndpointData.CreatedAt,
	)

	if err != nil {
		return nil, err
	}

	// Convert to types.Endpoint
	endpoint := &types.Endpoint{
		ID:          dbEndpointData.ID,
		TenantID:    dbEndpointData.TenantID,
		URL:         dbEndpointData.URL,
		AuthType:    dbEndpointData.AuthType,
		AuthConfig:  dbEndpointData.AuthConfig,
		TimeoutS:    dbEndpointData.TimeoutS,
		Concurrency: dbEndpointData.Concurrency,
		Backoff:     &types.BackoffPolicy{}, // Will be populated in endpointToResponse
		Status:      dbEndpointData.Status,
		CreatedAt:   dbEndpointData.CreatedAt,
	}

	return endpoint, err
}

func (eh *EndpointsHandler) endpointToResponse(endpoint *types.Endpoint) EndpointResponse {
	response := EndpointResponse{
		ID:          endpoint.ID,
		URL:         endpoint.URL,
		AuthType:    endpoint.AuthType,
		TimeoutS:    endpoint.TimeoutS,
		Concurrency: endpoint.Concurrency,
		Status:      endpoint.Status,
		CreatedAt:   endpoint.CreatedAt,
	}

	// Parse auth config
	if endpoint.AuthConfig != nil {
		var authConfig map[string]interface{}
		if err := json.Unmarshal(endpoint.AuthConfig, &authConfig); err == nil {
			response.AuthConfig = authConfig
		}
	}

	// Parse backoff config - we need to handle this differently since the struct has the wrong type
	// For now, we'll skip backoff parsing until we fix the type system
	// TODO: Fix the type mismatch between database storage and struct representation

	return response
}

func (eh *EndpointsHandler) validateCreateRequest(req *CreateEndpointRequest) error {
	if req.URL == "" {
		return fmt.Errorf("URL is required")
	}
	if req.TimeoutS <= 0 {
		return fmt.Errorf("timeout_s must be positive")
	}
	if req.Concurrency <= 0 {
		return fmt.Errorf("concurrency must be positive")
	}
	return nil
}

func (eh *EndpointsHandler) validateUpdateRequest(req *UpdateEndpointRequest) error {
	if req.TimeoutS != nil && *req.TimeoutS <= 0 {
		return fmt.Errorf("timeout_s must be positive")
	}
	if req.Concurrency != nil && *req.Concurrency <= 0 {
		return fmt.Errorf("concurrency must be positive")
	}
	return nil
}

// Request/Response types

type CreateEndpointRequest struct {
	URL         string                  `json:"url" binding:"required"`
	AuthType    string                  `json:"auth_type,omitempty"`
	AuthConfig  *map[string]interface{} `json:"auth_config,omitempty"`
	TimeoutS    int                     `json:"timeout_s" binding:"required"`
	Concurrency int                     `json:"concurrency" binding:"required"`
	Backoff     *map[string]interface{} `json:"backoff,omitempty"`
}

type UpdateEndpointRequest struct {
	URL         *string                 `json:"url,omitempty"`
	AuthType    *string                 `json:"auth_type,omitempty"`
	AuthConfig  *map[string]interface{} `json:"auth_config,omitempty"`
	TimeoutS    *int                    `json:"timeout_s,omitempty"`
	Concurrency *int                    `json:"concurrency,omitempty"`
	Backoff     *map[string]interface{} `json:"backoff,omitempty"`
	Status      *string                 `json:"status,omitempty"`
}

type EndpointResponse struct {
	ID          string                 `json:"id"`
	URL         string                 `json:"url"`
	AuthType    string                 `json:"auth_type,omitempty"`
	AuthConfig  map[string]interface{} `json:"auth_config,omitempty"`
	TimeoutS    int                    `json:"timeout_s"`
	Concurrency int                    `json:"concurrency"`
	Backoff     map[string]interface{} `json:"backoff,omitempty"`
	Status      string                 `json:"status"`
	CreatedAt   time.Time              `json:"created_at"`
}

type ListEndpointsResponse struct {
	Endpoints  []EndpointResponse `json:"endpoints"`
	TotalCount int                `json:"total_count"`
	Limit      int                `json:"limit"`
	Offset     int                `json:"offset"`
}

type EndpointTestResult struct {
	Success    bool      `json:"success"`
	StatusCode int       `json:"status_code,omitempty"`
	Latency    string    `json:"latency,omitempty"`
	Response   string    `json:"response,omitempty"`
	Error      string    `json:"error,omitempty"`
	TestedAt   time.Time `json:"tested_at"`
}

type EndpointStats struct {
	EndpointID         string    `json:"endpoint_id"`
	TotalAttempts      int64     `json:"total_attempts"`
	SuccessfulAttempts int64     `json:"successful_attempts"`
	FailedAttempts     int64     `json:"failed_attempts"`
	SuccessRate        float64   `json:"success_rate"`
	AvgLatencyMs       float64   `json:"avg_latency_ms"`
	UniqueEvents       int64     `json:"unique_events"`
	Since              time.Time `json:"since"`
	GeneratedAt        time.Time `json:"generated_at"`
}
