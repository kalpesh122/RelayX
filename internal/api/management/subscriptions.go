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

// SubscriptionsHandler handles subscription management operations
type SubscriptionsHandler struct {
	db *pg.DB
}

// NewSubscriptionsHandler creates a new subscriptions handler
func NewSubscriptionsHandler(db *pg.DB) *SubscriptionsHandler {
	return &SubscriptionsHandler{
		db: db,
	}
}

// RegisterRoutes registers subscription management routes
func (sh *SubscriptionsHandler) RegisterRoutes(router gin.IRouter) {
	subscriptions := router.Group("/subscriptions")
	{
		subscriptions.POST("", sh.CreateSubscription)
		subscriptions.GET("", sh.ListSubscriptions)
		subscriptions.GET("/:id", sh.GetSubscription)
		subscriptions.PUT("/:id", sh.UpdateSubscription)
		subscriptions.DELETE("/:id", sh.DeleteSubscription)
		subscriptions.POST("/:id/pause", sh.PauseSubscription)
		subscriptions.POST("/:id/resume", sh.ResumeSubscription)
		subscriptions.GET("/:id/stats", sh.GetSubscriptionStats)
	}
}

// CreateSubscription creates a new subscription
func (sh *SubscriptionsHandler) CreateSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	logger := observability.GetLogger(c.Request.Context())

	var req CreateSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body", "details": err.Error()})
		return
	}

	// Validate request
	if err := sh.validateCreateRequest(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Validate endpoint exists if provided
	if req.SinkType == "webhook" && req.EndpointID != nil {
		exists, err := sh.endpointExists(c.Request.Context(), tenantID, *req.EndpointID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate endpoint"})
			return
		}
		if !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Endpoint not found"})
			return
		}
	}

	// Serialize JSON fields
	var eventTypesJSON []byte
	var filtersJSON []byte
	var transformJSON []byte
	var queueCfgJSON []byte

	if len(req.EventTypes) > 0 {
		eventTypesJSON, _ = json.Marshal(req.EventTypes)
	}

	if req.Filters != nil {
		filtersJSON, _ = json.Marshal(req.Filters)
	}

	if req.Transform != nil {
		transformJSON, _ = json.Marshal(req.Transform)
	}

	if req.QueueCfg != nil {
		queueCfgJSON, _ = json.Marshal(req.QueueCfg)
	}

	// Create subscription
	subscription := &types.Subscription{
		ID:         types.NewSubscriptionID(),
		TenantID:   tenantID,
		SinkType:   req.SinkType,
		EndpointID: req.EndpointID,
		QueueCfg:   queueCfgJSON,
		Topic:      req.Topic,
		EventTypes: req.EventTypes,
		Filters:    filtersJSON,
		Transform:  transformJSON,
		ShardKeyPath: func() string {
			if req.ShardKeyPath != nil {
				return *req.ShardKeyPath
			}
			return ""
		}(),
		Status:    "active",
		CreatedAt: time.Now(),
	}

	query := `
		INSERT INTO subscriptions (
			id, tenant_id, sink_type, endpoint_id, queue_cfg, topic,
			event_types, filters, transform, shard_key_path, status, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
	`

	_, err := sh.db.Pool().Exec(c.Request.Context(), query,
		subscription.ID, subscription.TenantID, subscription.SinkType, subscription.EndpointID,
		subscription.QueueCfg, subscription.Topic, eventTypesJSON, subscription.Filters,
		subscription.Transform, subscription.ShardKeyPath, subscription.Status, subscription.CreatedAt)

	if err != nil {
		logger.Error("Failed to create subscription", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create subscription"})
		return
	}

	logger.Info("Subscription created",
		"subscription_id", subscription.ID,
		"sink_type", subscription.SinkType,
		"topic", subscription.Topic)

	response := sh.subscriptionToResponse(subscription)
	c.JSON(http.StatusCreated, response)
}

// ListSubscriptions lists subscriptions for a tenant
func (sh *SubscriptionsHandler) ListSubscriptions(c *gin.Context) {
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
	sinkType := c.Query("sink_type")
	topic := c.Query("topic")

	// Build query
	baseQuery := `
		SELECT s.id, s.tenant_id, s.sink_type, s.endpoint_id, s.queue_cfg, s.topic,
		       s.event_types, s.filters, s.transform, s.shard_key_path, s.status, s.created_at
		FROM subscriptions s
		WHERE s.tenant_id = $1
	`
	countQuery := `SELECT COUNT(*) FROM subscriptions s WHERE s.tenant_id = $1`

	args := []interface{}{tenantID}
	argIndex := 2

	if status != "" {
		baseQuery += " AND s.status = $" + strconv.Itoa(argIndex)
		countQuery += " AND s.status = $" + strconv.Itoa(argIndex)
		args = append(args, status)
		argIndex++
	}

	if sinkType != "" {
		baseQuery += " AND s.sink_type = $" + strconv.Itoa(argIndex)
		countQuery += " AND s.sink_type = $" + strconv.Itoa(argIndex)
		args = append(args, sinkType)
		argIndex++
	}

	if topic != "" {
		baseQuery += " AND s.topic = $" + strconv.Itoa(argIndex)
		countQuery += " AND s.topic = $" + strconv.Itoa(argIndex)
		args = append(args, topic)
		argIndex++
	}

	baseQuery += " ORDER BY s.created_at DESC LIMIT $" + strconv.Itoa(argIndex) + " OFFSET $" + strconv.Itoa(argIndex+1)
	args = append(args, limit, offset)

	// Get total count
	var totalCount int
	err := sh.db.Pool().QueryRow(c.Request.Context(), countQuery, args[:len(args)-2]...).Scan(&totalCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count subscriptions"})
		return
	}

	// Get subscriptions
	rows, err := sh.db.Pool().Query(c.Request.Context(), baseQuery, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list subscriptions"})
		return
	}
	defer rows.Close()

	var subscriptions []SubscriptionResponse
	for rows.Next() {
		subscription := &types.Subscription{}
		var eventTypesJSON []byte

		err := rows.Scan(
			&subscription.ID, &subscription.TenantID, &subscription.SinkType, &subscription.EndpointID,
			&subscription.QueueCfg, &subscription.Topic, &eventTypesJSON, &subscription.Filters,
			&subscription.Transform, &subscription.ShardKeyPath, &subscription.Status, &subscription.CreatedAt,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan subscription"})
			return
		}

		// Parse event types
		if eventTypesJSON != nil {
			json.Unmarshal(eventTypesJSON, &subscription.EventTypes)
		}

		subscriptions = append(subscriptions, sh.subscriptionToResponse(subscription))
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating subscriptions"})
		return
	}

	response := ListSubscriptionsResponse{
		Subscriptions: subscriptions,
		TotalCount:    totalCount,
		Limit:         limit,
		Offset:        offset,
	}

	c.JSON(http.StatusOK, response)
}

// GetSubscription retrieves a specific subscription
func (sh *SubscriptionsHandler) GetSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")

	subscription, err := sh.getSubscriptionByID(c.Request.Context(), tenantID, subscriptionID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get subscription"})
		return
	}

	response := sh.subscriptionToResponse(subscription)
	c.JSON(http.StatusOK, response)
}

// UpdateSubscription updates an existing subscription
func (sh *SubscriptionsHandler) UpdateSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	var req UpdateSubscriptionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body", "details": err.Error()})
		return
	}

	// Check if subscription exists
	_, err := sh.getSubscriptionByID(c.Request.Context(), tenantID, subscriptionID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get subscription"})
		return
	}

	// Validate endpoint if being updated
	if req.EndpointID != nil {
		exists, err := sh.endpointExists(c.Request.Context(), tenantID, *req.EndpointID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to validate endpoint"})
			return
		}
		if !exists {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Endpoint not found"})
			return
		}
	}

	// Build update query dynamically
	updates := []string{}
	args := []interface{}{}
	argIndex := 1

	if req.EndpointID != nil {
		updates = append(updates, "endpoint_id = $"+strconv.Itoa(argIndex))
		args = append(args, *req.EndpointID)
		argIndex++
	}

	if req.Topic != nil {
		updates = append(updates, "topic = $"+strconv.Itoa(argIndex))
		args = append(args, *req.Topic)
		argIndex++
	}

	if req.EventTypes != nil {
		eventTypesJSON, _ := json.Marshal(*req.EventTypes)
		updates = append(updates, "event_types = $"+strconv.Itoa(argIndex))
		args = append(args, eventTypesJSON)
		argIndex++
	}

	if req.Filters != nil {
		filtersJSON, _ := json.Marshal(*req.Filters)
		updates = append(updates, "filters = $"+strconv.Itoa(argIndex))
		args = append(args, filtersJSON)
		argIndex++
	}

	if req.Transform != nil {
		transformJSON, _ := json.Marshal(*req.Transform)
		updates = append(updates, "transform = $"+strconv.Itoa(argIndex))
		args = append(args, transformJSON)
		argIndex++
	}

	if req.ShardKeyPath != nil {
		updates = append(updates, "shard_key_path = $"+strconv.Itoa(argIndex))
		args = append(args, *req.ShardKeyPath)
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
	args = append(args, subscriptionID, tenantID)

	query := `UPDATE subscriptions SET ` +
		strings.Join(updates, ", ") +
		` WHERE id = $` + strconv.Itoa(argIndex) + ` AND tenant_id = $` + strconv.Itoa(argIndex+1)

	_, err = sh.db.Pool().Exec(c.Request.Context(), query, args...)
	if err != nil {
		logger.Error("Failed to update subscription", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to update subscription"})
		return
	}

	logger.Info("Subscription updated", "subscription_id", subscriptionID)

	// Return updated subscription
	updatedSub, _ := sh.getSubscriptionByID(c.Request.Context(), tenantID, subscriptionID)
	response := sh.subscriptionToResponse(updatedSub)
	c.JSON(http.StatusOK, response)
}

// DeleteSubscription deletes a subscription
func (sh *SubscriptionsHandler) DeleteSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	// Delete subscription
	result, err := sh.db.Pool().Exec(c.Request.Context(),
		"DELETE FROM subscriptions WHERE id = $1 AND tenant_id = $2",
		subscriptionID, tenantID)

	if err != nil {
		logger.Error("Failed to delete subscription", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to delete subscription"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found"})
		return
	}

	logger.Info("Subscription deleted", "subscription_id", subscriptionID)
	c.JSON(http.StatusNoContent, nil)
}

// PauseSubscription pauses a subscription
func (sh *SubscriptionsHandler) PauseSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	result, err := sh.db.Pool().Exec(c.Request.Context(),
		"UPDATE subscriptions SET status = 'paused' WHERE id = $1 AND tenant_id = $2 AND status = 'active'",
		subscriptionID, tenantID)

	if err != nil {
		logger.Error("Failed to pause subscription", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to pause subscription"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found or not active"})
		return
	}

	logger.Info("Subscription paused", "subscription_id", subscriptionID)
	c.JSON(http.StatusOK, gin.H{"message": "Subscription paused"})
}

// ResumeSubscription resumes a paused subscription
func (sh *SubscriptionsHandler) ResumeSubscription(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")
	logger := observability.GetLogger(c.Request.Context())

	result, err := sh.db.Pool().Exec(c.Request.Context(),
		"UPDATE subscriptions SET status = 'active' WHERE id = $1 AND tenant_id = $2 AND status = 'paused'",
		subscriptionID, tenantID)

	if err != nil {
		logger.Error("Failed to resume subscription", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to resume subscription"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found or not paused"})
		return
	}

	logger.Info("Subscription resumed", "subscription_id", subscriptionID)
	c.JSON(http.StatusOK, gin.H{"message": "Subscription resumed"})
}

// GetSubscriptionStats returns subscription statistics
func (sh *SubscriptionsHandler) GetSubscriptionStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("id")

	// Check if subscription exists
	_, err := sh.getSubscriptionByID(c.Request.Context(), tenantID, subscriptionID)
	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Subscription not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get subscription"})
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
			COUNT(*) as total_events,
			COUNT(DISTINCT event_id) as unique_events,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_deliveries,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_deliveries
		FROM delivery_attempts
		WHERE subscription_id = $1 AND created_at >= $2
	`

	stats := &SubscriptionStats{}
	err = sh.db.Pool().QueryRow(c.Request.Context(), query, subscriptionID, since).Scan(
		&stats.TotalEvents,
		&stats.UniqueEvents,
		&stats.SuccessfulDeliveries,
		&stats.FailedDeliveries,
	)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get subscription stats"})
		return
	}

	// Calculate derived metrics
	if stats.TotalEvents > 0 {
		stats.SuccessRate = float64(stats.SuccessfulDeliveries) / float64(stats.TotalEvents) * 100
	}

	stats.SubscriptionID = subscriptionID
	stats.Since = since
	stats.GeneratedAt = time.Now()

	c.JSON(http.StatusOK, stats)
}

// Helper methods

func (sh *SubscriptionsHandler) getSubscriptionByID(ctx context.Context, tenantID, subscriptionID string) (*types.Subscription, error) {
	query := `
		SELECT id, tenant_id, sink_type, endpoint_id, queue_cfg, topic,
		       event_types, filters, transform, shard_key_path, status, created_at
		FROM subscriptions
		WHERE id = $1 AND tenant_id = $2
	`

	subscription := &types.Subscription{}
	var eventTypesJSON []byte

	err := sh.db.Pool().QueryRow(ctx, query, subscriptionID, tenantID).Scan(
		&subscription.ID, &subscription.TenantID, &subscription.SinkType, &subscription.EndpointID,
		&subscription.QueueCfg, &subscription.Topic, &eventTypesJSON, &subscription.Filters,
		&subscription.Transform, &subscription.ShardKeyPath, &subscription.Status, &subscription.CreatedAt,
	)

	if err != nil {
		return nil, err
	}

	// Parse event types
	if eventTypesJSON != nil {
		json.Unmarshal(eventTypesJSON, &subscription.EventTypes)
	}

	return subscription, nil
}

func (sh *SubscriptionsHandler) endpointExists(ctx context.Context, tenantID, endpointID string) (bool, error) {
	var count int
	err := sh.db.Pool().QueryRow(ctx,
		"SELECT COUNT(*) FROM endpoints WHERE id = $1 AND tenant_id = $2",
		endpointID, tenantID).Scan(&count)

	return count > 0, err
}

func (sh *SubscriptionsHandler) subscriptionToResponse(sub *types.Subscription) SubscriptionResponse {
	response := SubscriptionResponse{
		ID:         sub.ID,
		SinkType:   sub.SinkType,
		EndpointID: sub.EndpointID,
		Topic:      sub.Topic,
		EventTypes: sub.EventTypes,
		ShardKeyPath: func() *string {
			if sub.ShardKeyPath != "" {
				return &sub.ShardKeyPath
			}
			return nil
		}(),
		Status:    sub.Status,
		CreatedAt: sub.CreatedAt,
	}

	// Parse queue config
	if sub.QueueCfg != nil {
		var queueCfg map[string]interface{}
		if err := json.Unmarshal(sub.QueueCfg, &queueCfg); err == nil {
			response.QueueCfg = queueCfg
		}
	}

	// Parse filters
	if sub.Filters != nil {
		var filters []types.FilterSpec
		if err := json.Unmarshal(sub.Filters, &filters); err == nil {
			response.Filters = filters
		}
	}

	// Parse transform
	if sub.Transform != nil {
		var transform types.TransformSpec
		if err := json.Unmarshal(sub.Transform, &transform); err == nil {
			response.Transform = &transform
		}
	}

	return response
}

func (sh *SubscriptionsHandler) validateCreateRequest(req *CreateSubscriptionRequest) error {
	if req.SinkType == "" {
		return fmt.Errorf("sink_type is required")
	}
	if req.SinkType == "webhook" && req.EndpointID == nil {
		return fmt.Errorf("endpoint_id is required for webhook subscriptions")
	}
	if req.Topic == "" {
		return fmt.Errorf("topic is required")
	}
	return nil
}

// Request/Response types

type CreateSubscriptionRequest struct {
	SinkType     string                  `json:"sink_type" binding:"required"`
	EndpointID   *string                 `json:"endpoint_id,omitempty"`
	QueueCfg     *map[string]interface{} `json:"queue_cfg,omitempty"`
	Topic        string                  `json:"topic" binding:"required"`
	EventTypes   []string                `json:"event_types,omitempty"`
	Filters      *[]types.FilterSpec     `json:"filters,omitempty"`
	Transform    *types.TransformSpec    `json:"transform,omitempty"`
	ShardKeyPath *string                 `json:"shard_key_path,omitempty"`
}

type UpdateSubscriptionRequest struct {
	EndpointID   *string                 `json:"endpoint_id,omitempty"`
	QueueCfg     *map[string]interface{} `json:"queue_cfg,omitempty"`
	Topic        *string                 `json:"topic,omitempty"`
	EventTypes   *[]string               `json:"event_types,omitempty"`
	Filters      *[]types.FilterSpec     `json:"filters,omitempty"`
	Transform    *types.TransformSpec    `json:"transform,omitempty"`
	ShardKeyPath *string                 `json:"shard_key_path,omitempty"`
	Status       *string                 `json:"status,omitempty"`
}

type SubscriptionResponse struct {
	ID           string                 `json:"id"`
	SinkType     string                 `json:"sink_type"`
	EndpointID   *string                `json:"endpoint_id,omitempty"`
	QueueCfg     map[string]interface{} `json:"queue_cfg,omitempty"`
	Topic        string                 `json:"topic"`
	EventTypes   []string               `json:"event_types,omitempty"`
	Filters      []types.FilterSpec     `json:"filters,omitempty"`
	Transform    *types.TransformSpec   `json:"transform,omitempty"`
	ShardKeyPath *string                `json:"shard_key_path,omitempty"`
	Status       string                 `json:"status"`
	CreatedAt    time.Time              `json:"created_at"`
}

type ListSubscriptionsResponse struct {
	Subscriptions []SubscriptionResponse `json:"subscriptions"`
	TotalCount    int                    `json:"total_count"`
	Limit         int                    `json:"limit"`
	Offset        int                    `json:"offset"`
}

type SubscriptionStats struct {
	SubscriptionID       string    `json:"subscription_id"`
	TotalEvents          int64     `json:"total_events"`
	UniqueEvents         int64     `json:"unique_events"`
	SuccessfulDeliveries int64     `json:"successful_deliveries"`
	FailedDeliveries     int64     `json:"failed_deliveries"`
	SuccessRate          float64   `json:"success_rate"`
	Since                time.Time `json:"since"`
	GeneratedAt          time.Time `json:"generated_at"`
}
