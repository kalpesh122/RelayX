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
)

// DeliveryHandler handles delivery search and management operations
type DeliveryHandler struct {
	db *pg.DB
}

// NewDeliveryHandler creates a new delivery handler
func NewDeliveryHandler(db *pg.DB) *DeliveryHandler {
	return &DeliveryHandler{
		db: db,
	}
}

// RegisterRoutes registers delivery management routes
func (dh *DeliveryHandler) RegisterRoutes(router gin.IRouter) {
	delivery := router.Group("/delivery")
	{
		// Delivery attempts
		delivery.GET("/attempts", dh.SearchDeliveryAttempts)
		delivery.GET("/attempts/:attempt_id", dh.GetDeliveryAttempt)

		// Event delivery history
		delivery.GET("/events/:event_id/attempts", dh.GetEventDeliveryHistory)

		// Statistics
		delivery.GET("/stats", dh.GetDeliveryStats)
		delivery.GET("/stats/endpoints/:endpoint_id", dh.GetEndpointDeliveryStats)
		delivery.GET("/stats/subscriptions/:subscription_id", dh.GetSubscriptionDeliveryStats)
	}

	// Dead Letter Queue (DLQ) management
	dlq := router.Group("/dlq")
	{
		dlq.GET("/items", dh.ListDLQItems)
		dlq.GET("/items/:item_id", dh.GetDLQItem)
		dlq.POST("/items/:item_id/retry", dh.RetryDLQItem)
		dlq.POST("/items/:item_id/discard", dh.DiscardDLQItem)
		dlq.POST("/items/bulk/retry", dh.BulkRetryDLQItems)
		dlq.POST("/items/bulk/discard", dh.BulkDiscardDLQItems)
		dlq.DELETE("/items/cleanup", dh.CleanupDLQItems)
		dlq.GET("/stats", dh.GetDLQStats)
	}
}

// SearchDeliveryAttempts searches delivery attempts with filters
func (dh *DeliveryHandler) SearchDeliveryAttempts(c *gin.Context) {
	tenantID := c.GetString("tenant_id")

	// Parse query parameters
	params := parseDeliverySearchParams(c)

	// Build query
	query, args := dh.buildDeliverySearchQuery(tenantID, params)

	// Execute query
	rows, err := dh.db.Pool().Query(c.Request.Context(), query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to search delivery attempts"})
		return
	}
	defer rows.Close()

	var attempts []DeliveryAttemptResponse
	for rows.Next() {
		var attempt DeliveryAttemptResponse
		var headersJSON []byte

		err := rows.Scan(
			&attempt.ID, &attempt.EventID, &attempt.TenantID, &attempt.SubscriptionID,
			&attempt.EndpointID, &attempt.AttemptNo, &attempt.Status, &attempt.HTTPCode,
			&attempt.LatencyMs, &attempt.ResponseSnippet, &attempt.ErrorKind,
			&headersJSON, &attempt.CreatedAt,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan delivery attempt"})
			return
		}

		// Parse headers if present
		if headersJSON != nil {
			json.Unmarshal(headersJSON, &attempt.ResponseHeaders)
		}

		attempts = append(attempts, attempt)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating delivery attempts"})
		return
	}

	// Get total count for pagination
	countQuery, countArgs := dh.buildDeliveryCountQuery(tenantID, params)
	var totalCount int
	err = dh.db.Pool().QueryRow(c.Request.Context(), countQuery, countArgs...).Scan(&totalCount)
	if err != nil {
		totalCount = len(attempts) // Fallback
	}

	response := SearchDeliveryAttemptsResponse{
		Attempts:   attempts,
		TotalCount: totalCount,
		Limit:      params.Limit,
		Offset:     params.Offset,
	}

	c.JSON(http.StatusOK, response)
}

// GetDeliveryAttempt retrieves a specific delivery attempt
func (dh *DeliveryHandler) GetDeliveryAttempt(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	attemptID := c.Param("attempt_id")

	query := `
		SELECT da.id, da.event_id, da.tenant_id, da.subscription_id, da.endpoint_id,
		       da.attempt_no, da.status, da.http_code, da.latency_ms,
		       da.response_snippet, da.error_kind, da.headers, da.created_at,
		       e.type as event_type, e.source as event_source,
		       s.topic as subscription_topic,
		       ep.url as endpoint_url
		FROM delivery_attempts da
		LEFT JOIN events e ON da.event_id = e.id
		LEFT JOIN subscriptions s ON da.subscription_id = s.id
		LEFT JOIN endpoints ep ON da.endpoint_id = ep.id
		WHERE da.id = $1 AND da.tenant_id = $2
	`

	var attempt DetailedDeliveryAttemptResponse
	var headersJSON []byte

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, attemptID, tenantID).Scan(
		&attempt.ID, &attempt.EventID, &attempt.TenantID, &attempt.SubscriptionID,
		&attempt.EndpointID, &attempt.AttemptNo, &attempt.Status, &attempt.HTTPCode,
		&attempt.LatencyMs, &attempt.ResponseSnippet, &attempt.ErrorKind,
		&headersJSON, &attempt.CreatedAt, &attempt.EventType, &attempt.EventSource,
		&attempt.SubscriptionTopic, &attempt.EndpointURL,
	)

	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "Delivery attempt not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get delivery attempt"})
		return
	}

	// Parse headers
	if headersJSON != nil {
		json.Unmarshal(headersJSON, &attempt.ResponseHeaders)
	}

	c.JSON(http.StatusOK, attempt)
}

// GetEventDeliveryHistory gets delivery history for a specific event
func (dh *DeliveryHandler) GetEventDeliveryHistory(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	eventID := c.Param("event_id")

	query := `
		SELECT da.id, da.event_id, da.tenant_id, da.subscription_id, da.endpoint_id,
		       da.attempt_no, da.status, da.http_code, da.latency_ms,
		       da.response_snippet, da.error_kind, da.headers, da.created_at,
		       s.topic as subscription_topic,
		       ep.url as endpoint_url
		FROM delivery_attempts da
		LEFT JOIN subscriptions s ON da.subscription_id = s.id
		LEFT JOIN endpoints ep ON da.endpoint_id = ep.id
		WHERE da.event_id = $1 AND da.tenant_id = $2
		ORDER BY da.attempt_no ASC, da.created_at ASC
	`

	rows, err := dh.db.Pool().Query(c.Request.Context(), query, eventID, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get event delivery history"})
		return
	}
	defer rows.Close()

	var attempts []EventDeliveryHistoryItem
	for rows.Next() {
		var attempt EventDeliveryHistoryItem
		var headersJSON []byte

		err := rows.Scan(
			&attempt.ID, &attempt.EventID, &attempt.TenantID, &attempt.SubscriptionID,
			&attempt.EndpointID, &attempt.AttemptNo, &attempt.Status, &attempt.HTTPCode,
			&attempt.LatencyMs, &attempt.ResponseSnippet, &attempt.ErrorKind,
			&headersJSON, &attempt.CreatedAt, &attempt.SubscriptionTopic, &attempt.EndpointURL,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan delivery history"})
			return
		}

		// Parse headers
		if headersJSON != nil {
			json.Unmarshal(headersJSON, &attempt.ResponseHeaders)
		}

		attempts = append(attempts, attempt)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating delivery history"})
		return
	}

	response := EventDeliveryHistoryResponse{
		EventID:  eventID,
		Attempts: attempts,
	}

	c.JSON(http.StatusOK, response)
}

// GetDeliveryStats returns overall delivery statistics
func (dh *DeliveryHandler) GetDeliveryStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")

	// Parse time range
	since := time.Now().Add(-24 * time.Hour) // Default to last 24 hours
	if sinceStr := c.Query("since"); sinceStr != "" {
		if parsed, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = parsed
		}
	}

	until := time.Now()
	if untilStr := c.Query("until"); untilStr != "" {
		if parsed, err := time.Parse(time.RFC3339, untilStr); err == nil {
			until = parsed
		}
	}

	query := `
		SELECT 
			COUNT(*) as total_attempts,
			COUNT(DISTINCT event_id) as unique_events,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms,
			MIN(latency_ms) as min_latency_ms,
			MAX(latency_ms) as max_latency_ms,
			COUNT(DISTINCT endpoint_id) as unique_endpoints,
			COUNT(DISTINCT subscription_id) as unique_subscriptions
		FROM delivery_attempts
		WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3
	`

	stats := &DeliveryStats{
		TenantID:    tenantID,
		Since:       since,
		Until:       until,
		GeneratedAt: time.Now(),
	}

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, tenantID, since, until).Scan(
		&stats.TotalAttempts, &stats.UniqueEvents, &stats.SuccessfulAttempts,
		&stats.FailedAttempts, &stats.AvgLatencyMs, &stats.MinLatencyMs,
		&stats.MaxLatencyMs, &stats.UniqueEndpoints, &stats.UniqueSubscriptions,
	)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get delivery stats"})
		return
	}

	// Calculate derived metrics
	if stats.TotalAttempts > 0 {
		stats.SuccessRate = float64(stats.SuccessfulAttempts) / float64(stats.TotalAttempts) * 100
		stats.FailureRate = float64(stats.FailedAttempts) / float64(stats.TotalAttempts) * 100
	}

	c.JSON(http.StatusOK, stats)
}

// ListDLQItems lists items in the dead letter queue
func (dh *DeliveryHandler) ListDLQItems(c *gin.Context) {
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

	reason := c.Query("reason")
	endpointID := c.Query("endpoint_id")

	// Build query
	baseQuery := `
		SELECT d.id, d.tenant_id, d.event_id, d.subscription_id, d.endpoint_id,
		       d.reason, d.error_detail, d.created_at,
		       e.type as event_type, e.source as event_source,
		       s.topic as subscription_topic,
		       ep.url as endpoint_url
		FROM dlq_items d
		LEFT JOIN events e ON d.event_id = e.id
		LEFT JOIN subscriptions s ON d.subscription_id = s.id
		LEFT JOIN endpoints ep ON d.endpoint_id = ep.id
		WHERE d.tenant_id = $1
	`
	countQuery := `SELECT COUNT(*) FROM dlq_items d WHERE d.tenant_id = $1`

	args := []interface{}{tenantID}
	argIndex := 2

	if reason != "" {
		baseQuery += " AND d.reason = $" + strconv.Itoa(argIndex)
		countQuery += " AND d.reason = $" + strconv.Itoa(argIndex)
		args = append(args, reason)
		argIndex++
	}

	if endpointID != "" {
		baseQuery += " AND d.endpoint_id = $" + strconv.Itoa(argIndex)
		countQuery += " AND d.endpoint_id = $" + strconv.Itoa(argIndex)
		args = append(args, endpointID)
		argIndex++
	}

	baseQuery += " ORDER BY d.created_at DESC LIMIT $" + strconv.Itoa(argIndex) + " OFFSET $" + strconv.Itoa(argIndex+1)
	args = append(args, limit, offset)

	// Get total count
	var totalCount int
	err := dh.db.Pool().QueryRow(c.Request.Context(), countQuery, args[:len(args)-2]...).Scan(&totalCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to count DLQ items"})
		return
	}

	// Get DLQ items
	rows, err := dh.db.Pool().Query(c.Request.Context(), baseQuery, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to list DLQ items"})
		return
	}
	defer rows.Close()

	var items []DLQItemResponse
	for rows.Next() {
		var item DLQItemResponse

		err := rows.Scan(
			&item.ID, &item.TenantID, &item.EventID, &item.SubscriptionID,
			&item.EndpointID, &item.Reason, &item.ErrorDetail, &item.CreatedAt,
			&item.EventType, &item.EventSource, &item.SubscriptionTopic, &item.EndpointURL,
		)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to scan DLQ item"})
			return
		}

		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error iterating DLQ items"})
		return
	}

	response := ListDLQItemsResponse{
		Items:      items,
		TotalCount: totalCount,
		Limit:      limit,
		Offset:     offset,
	}

	c.JSON(http.StatusOK, response)
}

// RetryDLQItem retries a single DLQ item
func (dh *DeliveryHandler) RetryDLQItem(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	itemID := c.Param("item_id")
	logger := observability.GetLogger(c.Request.Context())

	// Begin transaction
	tx, err := dh.db.Pool().Begin(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to retry DLQ item"})
		return
	}
	defer tx.Rollback(c.Request.Context())

	// Get DLQ item details
	var eventID, subscriptionID, endpointID string
	err = tx.QueryRow(c.Request.Context(),
		"SELECT event_id, subscription_id, endpoint_id FROM dlq_items WHERE id = $1 AND tenant_id = $2",
		itemID, tenantID).Scan(&eventID, &subscriptionID, &endpointID)

	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "DLQ item not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get DLQ item"})
		return
	}

	// Create new delivery task
	taskID := generateTaskID()
	now := time.Now()

	insertTaskQuery := `
		INSERT INTO delivery_tasks (id, tenant_id, event_id, subscription_id, endpoint_id, attempt, status, scheduled_for, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, 0, 'pending', $6, $7, $8)
	`

	_, err = tx.Exec(c.Request.Context(), insertTaskQuery,
		taskID, tenantID, eventID, subscriptionID, endpointID, now, now, now)

	if err != nil {
		logger.Error("Failed to create retry delivery task", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to create retry task"})
		return
	}

	// Remove from DLQ
	_, err = tx.Exec(c.Request.Context(),
		"DELETE FROM dlq_items WHERE id = $1 AND tenant_id = $2",
		itemID, tenantID)

	if err != nil {
		logger.Error("Failed to remove item from DLQ", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to remove from DLQ"})
		return
	}

	// Commit transaction
	if err := tx.Commit(c.Request.Context()); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to commit retry"})
		return
	}

	logger.Info("DLQ item retried", "item_id", itemID, "task_id", taskID)

	c.JSON(http.StatusOK, gin.H{
		"message": "DLQ item queued for retry",
		"task_id": taskID,
	})
}

// DiscardDLQItem permanently discards a DLQ item
func (dh *DeliveryHandler) DiscardDLQItem(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	itemID := c.Param("item_id")
	logger := observability.GetLogger(c.Request.Context())

	result, err := dh.db.Pool().Exec(c.Request.Context(),
		"DELETE FROM dlq_items WHERE id = $1 AND tenant_id = $2",
		itemID, tenantID)

	if err != nil {
		logger.Error("Failed to discard DLQ item", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to discard DLQ item"})
		return
	}

	if result.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "DLQ item not found"})
		return
	}

	logger.Info("DLQ item discarded", "item_id", itemID)
	c.JSON(http.StatusOK, gin.H{"message": "DLQ item discarded"})
}

// GetEndpointDeliveryStats returns delivery statistics for a specific endpoint
func (dh *DeliveryHandler) GetEndpointDeliveryStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	endpointID := c.Param("endpoint_id")

	since := time.Now().Add(-24 * time.Hour)
	if sinceStr := c.Query("since"); sinceStr != "" {
		if parsed, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = parsed
		}
	}

	query := `
		SELECT 
			COUNT(*) as total_attempts,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms
		FROM delivery_attempts
		WHERE endpoint_id = $1 AND tenant_id = $2 AND created_at >= $3
	`

	var totalAttempts, successfulAttempts, failedAttempts int64
	var avgLatencyMs *float64

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, endpointID, tenantID, since).Scan(
		&totalAttempts, &successfulAttempts, &failedAttempts, &avgLatencyMs)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get endpoint delivery stats"})
		return
	}

	stats := map[string]interface{}{
		"endpoint_id":         endpointID,
		"total_attempts":      totalAttempts,
		"successful_attempts": successfulAttempts,
		"failed_attempts":     failedAttempts,
		"avg_latency_ms":      avgLatencyMs,
		"since":               since,
		"generated_at":        time.Now(),
	}

	if totalAttempts > 0 {
		stats["success_rate"] = float64(successfulAttempts) / float64(totalAttempts) * 100
	}

	c.JSON(http.StatusOK, stats)
}

// GetSubscriptionDeliveryStats returns delivery statistics for a specific subscription
func (dh *DeliveryHandler) GetSubscriptionDeliveryStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	subscriptionID := c.Param("subscription_id")

	since := time.Now().Add(-24 * time.Hour)
	if sinceStr := c.Query("since"); sinceStr != "" {
		if parsed, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			since = parsed
		}
	}

	query := `
		SELECT 
			COUNT(*) as total_attempts,
			COUNT(DISTINCT event_id) as unique_events,
			COUNT(CASE WHEN status = 'success' THEN 1 END) as successful_attempts,
			COUNT(CASE WHEN status = 'fail' THEN 1 END) as failed_attempts,
			AVG(latency_ms) as avg_latency_ms
		FROM delivery_attempts
		WHERE subscription_id = $1 AND tenant_id = $2 AND created_at >= $3
	`

	var totalAttempts, uniqueEvents, successfulAttempts, failedAttempts int64
	var avgLatencyMs *float64

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, subscriptionID, tenantID, since).Scan(
		&totalAttempts, &uniqueEvents, &successfulAttempts, &failedAttempts, &avgLatencyMs)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get subscription delivery stats"})
		return
	}

	stats := map[string]interface{}{
		"subscription_id":     subscriptionID,
		"total_attempts":      totalAttempts,
		"unique_events":       uniqueEvents,
		"successful_attempts": successfulAttempts,
		"failed_attempts":     failedAttempts,
		"avg_latency_ms":      avgLatencyMs,
		"since":               since,
		"generated_at":        time.Now(),
	}

	if totalAttempts > 0 {
		stats["success_rate"] = float64(successfulAttempts) / float64(totalAttempts) * 100
	}

	c.JSON(http.StatusOK, stats)
}

// BulkRetryDLQItems retries multiple DLQ items
func (dh *DeliveryHandler) BulkRetryDLQItems(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	logger := observability.GetLogger(c.Request.Context())

	var req BulkDLQRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if len(req.ItemIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No items specified"})
		return
	}

	if len(req.ItemIDs) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Maximum 100 items allowed per bulk operation"})
		return
	}

	var successful, failed int
	for _, itemID := range req.ItemIDs {
		// This is a simplified version - in production you'd want to do this in a single transaction
		err := dh.retryDLQItemByID(c.Request.Context(), tenantID, itemID)
		if err != nil {
			logger.Error("Failed to retry DLQ item", "item_id", itemID, "error", err)
			failed++
		} else {
			successful++
		}
	}

	logger.Info("Bulk retry DLQ items completed",
		"successful", successful, "failed", failed)

	c.JSON(http.StatusOK, gin.H{
		"message":    "Bulk retry completed",
		"successful": successful,
		"failed":     failed,
	})
}

// BulkDiscardDLQItems discards multiple DLQ items
func (dh *DeliveryHandler) BulkDiscardDLQItems(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	logger := observability.GetLogger(c.Request.Context())

	var req BulkDLQRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body"})
		return
	}

	if len(req.ItemIDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No items specified"})
		return
	}

	if len(req.ItemIDs) > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Maximum 100 items allowed per bulk operation"})
		return
	}

	// Build IN clause with placeholders
	placeholders := make([]string, len(req.ItemIDs))
	args := []interface{}{tenantID}

	for i, itemID := range req.ItemIDs {
		placeholders[i] = "$" + strconv.Itoa(i+2)
		args = append(args, itemID)
	}

	query := "DELETE FROM dlq_items WHERE tenant_id = $1 AND id IN (" + strings.Join(placeholders, ",") + ")"
	result, err := dh.db.Pool().Exec(c.Request.Context(), query, args...)

	if err != nil {
		logger.Error("Failed to bulk discard DLQ items", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to discard items"})
		return
	}

	discarded := result.RowsAffected()
	logger.Info("Bulk discard DLQ items completed", "discarded", discarded)

	c.JSON(http.StatusOK, gin.H{
		"message":   "Bulk discard completed",
		"discarded": discarded,
	})
}

// CleanupDLQItems removes old DLQ items
func (dh *DeliveryHandler) CleanupDLQItems(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	logger := observability.GetLogger(c.Request.Context())

	// Default to items older than 30 days
	olderThan := 30 * 24 * time.Hour
	if olderThanStr := c.Query("older_than"); olderThanStr != "" {
		if duration, err := time.ParseDuration(olderThanStr); err == nil {
			olderThan = duration
		}
	}

	cutoff := time.Now().Add(-olderThan)

	result, err := dh.db.Pool().Exec(c.Request.Context(),
		"DELETE FROM dlq_items WHERE tenant_id = $1 AND created_at < $2",
		tenantID, cutoff)

	if err != nil {
		logger.Error("Failed to cleanup DLQ items", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to cleanup DLQ items"})
		return
	}

	deleted := result.RowsAffected()
	logger.Info("DLQ cleanup completed", "deleted", deleted, "cutoff", cutoff)

	c.JSON(http.StatusOK, gin.H{
		"message": "DLQ cleanup completed",
		"deleted": deleted,
		"cutoff":  cutoff.Format(time.RFC3339),
	})
}

// GetDLQStats returns DLQ statistics
func (dh *DeliveryHandler) GetDLQStats(c *gin.Context) {
	tenantID := c.GetString("tenant_id")

	query := `
		SELECT 
			COUNT(*) as total_items,
			COUNT(DISTINCT reason) as unique_reasons,
			COUNT(DISTINCT endpoint_id) as unique_endpoints,
			MIN(created_at) as oldest_item,
			MAX(created_at) as newest_item
		FROM dlq_items
		WHERE tenant_id = $1
	`

	var totalItems, uniqueReasons, uniqueEndpoints int64
	var oldestItem, newestItem *time.Time

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, tenantID).Scan(
		&totalItems, &uniqueReasons, &uniqueEndpoints, &oldestItem, &newestItem)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get DLQ stats"})
		return
	}

	// Get reason breakdown
	reasonQuery := `
		SELECT reason, COUNT(*) as count
		FROM dlq_items
		WHERE tenant_id = $1
		GROUP BY reason
		ORDER BY count DESC
		LIMIT 10
	`

	rows, err := dh.db.Pool().Query(c.Request.Context(), reasonQuery, tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get reason breakdown"})
		return
	}
	defer rows.Close()

	reasonBreakdown := make(map[string]int64)
	for rows.Next() {
		var reason string
		var count int64
		if err := rows.Scan(&reason, &count); err == nil {
			reasonBreakdown[reason] = count
		}
	}

	stats := map[string]interface{}{
		"tenant_id":        tenantID,
		"total_items":      totalItems,
		"unique_reasons":   uniqueReasons,
		"unique_endpoints": uniqueEndpoints,
		"oldest_item":      oldestItem,
		"newest_item":      newestItem,
		"reason_breakdown": reasonBreakdown,
		"generated_at":     time.Now(),
	}

	c.JSON(http.StatusOK, stats)
}

// GetDLQItem retrieves a specific DLQ item
func (dh *DeliveryHandler) GetDLQItem(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	itemID := c.Param("item_id")

	query := `
		SELECT d.id, d.tenant_id, d.event_id, d.subscription_id, d.endpoint_id,
		       d.reason, d.error_detail, d.created_at,
		       e.type as event_type, e.source as event_source, e.payload as event_payload,
		       s.topic as subscription_topic,
		       ep.url as endpoint_url
		FROM dlq_items d
		LEFT JOIN events e ON d.event_id = e.id
		LEFT JOIN subscriptions s ON d.subscription_id = s.id
		LEFT JOIN endpoints ep ON d.endpoint_id = ep.id
		WHERE d.id = $1 AND d.tenant_id = $2
	`

	var item DetailedDLQItemResponse
	var eventPayload []byte

	err := dh.db.Pool().QueryRow(c.Request.Context(), query, itemID, tenantID).Scan(
		&item.ID, &item.TenantID, &item.EventID, &item.SubscriptionID,
		&item.EndpointID, &item.Reason, &item.ErrorDetail, &item.CreatedAt,
		&item.EventType, &item.EventSource, &eventPayload,
		&item.SubscriptionTopic, &item.EndpointURL,
	)

	if err != nil {
		if err.Error() == "no rows in result set" {
			c.JSON(http.StatusNotFound, gin.H{"error": "DLQ item not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get DLQ item"})
		return
	}

	// Parse event payload if present
	if eventPayload != nil {
		var payload map[string]interface{}
		if err := json.Unmarshal(eventPayload, &payload); err == nil {
			item.EventPayload = payload
		}
	}

	c.JSON(http.StatusOK, item)
}

// Helper method for bulk retry
func (dh *DeliveryHandler) retryDLQItemByID(ctx context.Context, tenantID, itemID string) error {
	tx, err := dh.db.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Get DLQ item details
	var eventID, subscriptionID, endpointID string
	err = tx.QueryRow(ctx,
		"SELECT event_id, subscription_id, endpoint_id FROM dlq_items WHERE id = $1 AND tenant_id = $2",
		itemID, tenantID).Scan(&eventID, &subscriptionID, &endpointID)

	if err != nil {
		return err
	}

	// Create new delivery task
	taskID := generateTaskID()
	now := time.Now()

	_, err = tx.Exec(ctx,
		"INSERT INTO delivery_tasks (id, tenant_id, event_id, subscription_id, endpoint_id, attempt, status, scheduled_for, created_at, updated_at) VALUES ($1, $2, $3, $4, $5, 0, 'pending', $6, $7, $8)",
		taskID, tenantID, eventID, subscriptionID, endpointID, now, now, now)

	if err != nil {
		return err
	}

	// Remove from DLQ
	_, err = tx.Exec(ctx, "DELETE FROM dlq_items WHERE id = $1 AND tenant_id = $2", itemID, tenantID)
	if err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// Additional request/response types

type BulkDLQRequest struct {
	ItemIDs []string `json:"item_ids" binding:"required"`
}

type DetailedDLQItemResponse struct {
	DLQItemResponse
	EventPayload interface{} `json:"event_payload,omitempty"`
}

// Helper methods

func parseDeliverySearchParams(c *gin.Context) *DeliverySearchParams {
	params := &DeliverySearchParams{
		Limit:  50,
		Offset: 0,
	}

	if limitStr := c.Query("limit"); limitStr != "" {
		if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 && limit <= 1000 {
			params.Limit = limit
		}
	}

	if offsetStr := c.Query("offset"); offsetStr != "" {
		if offset, err := strconv.Atoi(offsetStr); err == nil && offset >= 0 {
			params.Offset = offset
		}
	}

	params.EventID = c.Query("event_id")
	params.EndpointID = c.Query("endpoint_id")
	params.SubscriptionID = c.Query("subscription_id")
	params.Status = c.Query("status")
	params.ErrorKind = c.Query("error_kind")

	if sinceStr := c.Query("since"); sinceStr != "" {
		if since, err := time.Parse(time.RFC3339, sinceStr); err == nil {
			params.Since = &since
		}
	}

	if untilStr := c.Query("until"); untilStr != "" {
		if until, err := time.Parse(time.RFC3339, untilStr); err == nil {
			params.Until = &until
		}
	}

	return params
}

func (dh *DeliveryHandler) buildDeliverySearchQuery(tenantID string, params *DeliverySearchParams) (string, []interface{}) {
	baseQuery := `
		SELECT da.id, da.event_id, da.tenant_id, da.subscription_id, da.endpoint_id,
		       da.attempt_no, da.status, da.http_code, da.latency_ms,
		       da.response_snippet, da.error_kind, da.headers, da.created_at
		FROM delivery_attempts da
		WHERE da.tenant_id = $1
	`

	args := []interface{}{tenantID}
	argIndex := 2

	if params.EventID != "" {
		baseQuery += " AND da.event_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.EventID)
		argIndex++
	}

	if params.EndpointID != "" {
		baseQuery += " AND da.endpoint_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.EndpointID)
		argIndex++
	}

	if params.SubscriptionID != "" {
		baseQuery += " AND da.subscription_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.SubscriptionID)
		argIndex++
	}

	if params.Status != "" {
		baseQuery += " AND da.status = $" + strconv.Itoa(argIndex)
		args = append(args, params.Status)
		argIndex++
	}

	if params.ErrorKind != "" {
		baseQuery += " AND da.error_kind = $" + strconv.Itoa(argIndex)
		args = append(args, params.ErrorKind)
		argIndex++
	}

	if params.Since != nil {
		baseQuery += " AND da.created_at >= $" + strconv.Itoa(argIndex)
		args = append(args, *params.Since)
		argIndex++
	}

	if params.Until != nil {
		baseQuery += " AND da.created_at <= $" + strconv.Itoa(argIndex)
		args = append(args, *params.Until)
		argIndex++
	}

	baseQuery += " ORDER BY da.created_at DESC LIMIT $" + strconv.Itoa(argIndex) + " OFFSET $" + strconv.Itoa(argIndex+1)
	args = append(args, params.Limit, params.Offset)

	return baseQuery, args
}

func (dh *DeliveryHandler) buildDeliveryCountQuery(tenantID string, params *DeliverySearchParams) (string, []interface{}) {
	// Similar to buildDeliverySearchQuery but just for counting
	countQuery := `SELECT COUNT(*) FROM delivery_attempts da WHERE da.tenant_id = $1`
	args := []interface{}{tenantID}
	argIndex := 2

	if params.EventID != "" {
		countQuery += " AND da.event_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.EventID)
		argIndex++
	}

	if params.EndpointID != "" {
		countQuery += " AND da.endpoint_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.EndpointID)
		argIndex++
	}

	if params.SubscriptionID != "" {
		countQuery += " AND da.subscription_id = $" + strconv.Itoa(argIndex)
		args = append(args, params.SubscriptionID)
		argIndex++
	}

	if params.Status != "" {
		countQuery += " AND da.status = $" + strconv.Itoa(argIndex)
		args = append(args, params.Status)
		argIndex++
	}

	if params.ErrorKind != "" {
		countQuery += " AND da.error_kind = $" + strconv.Itoa(argIndex)
		args = append(args, params.ErrorKind)
		argIndex++
	}

	if params.Since != nil {
		countQuery += " AND da.created_at >= $" + strconv.Itoa(argIndex)
		args = append(args, *params.Since)
		argIndex++
	}

	if params.Until != nil {
		countQuery += " AND da.created_at <= $" + strconv.Itoa(argIndex)
		args = append(args, *params.Until)
		argIndex++
	}

	return countQuery, args
}

func generateTaskID() string {
	// This should use the same ULID generation as the main types package
	return fmt.Sprintf("task_%d", time.Now().UnixNano())
}

// Request/Response types

type DeliverySearchParams struct {
	EventID        string     `json:"event_id,omitempty"`
	EndpointID     string     `json:"endpoint_id,omitempty"`
	SubscriptionID string     `json:"subscription_id,omitempty"`
	Status         string     `json:"status,omitempty"`
	ErrorKind      string     `json:"error_kind,omitempty"`
	Since          *time.Time `json:"since,omitempty"`
	Until          *time.Time `json:"until,omitempty"`
	Limit          int        `json:"limit"`
	Offset         int        `json:"offset"`
}

type DeliveryAttemptResponse struct {
	ID              string                 `json:"id"`
	EventID         string                 `json:"event_id"`
	TenantID        string                 `json:"tenant_id"`
	SubscriptionID  string                 `json:"subscription_id"`
	EndpointID      string                 `json:"endpoint_id"`
	AttemptNo       int                    `json:"attempt_no"`
	Status          string                 `json:"status"`
	HTTPCode        *int                   `json:"http_code,omitempty"`
	LatencyMs       *int                   `json:"latency_ms,omitempty"`
	ResponseSnippet *string                `json:"response_snippet,omitempty"`
	ErrorKind       *string                `json:"error_kind,omitempty"`
	ResponseHeaders map[string]interface{} `json:"response_headers,omitempty"`
	CreatedAt       time.Time              `json:"created_at"`
}

type DetailedDeliveryAttemptResponse struct {
	DeliveryAttemptResponse
	EventType         *string `json:"event_type,omitempty"`
	EventSource       *string `json:"event_source,omitempty"`
	SubscriptionTopic *string `json:"subscription_topic,omitempty"`
	EndpointURL       *string `json:"endpoint_url,omitempty"`
}

type SearchDeliveryAttemptsResponse struct {
	Attempts   []DeliveryAttemptResponse `json:"attempts"`
	TotalCount int                       `json:"total_count"`
	Limit      int                       `json:"limit"`
	Offset     int                       `json:"offset"`
}

type EventDeliveryHistoryItem struct {
	ID                string                 `json:"id"`
	EventID           string                 `json:"event_id"`
	TenantID          string                 `json:"tenant_id"`
	SubscriptionID    string                 `json:"subscription_id"`
	EndpointID        string                 `json:"endpoint_id"`
	AttemptNo         int                    `json:"attempt_no"`
	Status            string                 `json:"status"`
	HTTPCode          *int                   `json:"http_code,omitempty"`
	LatencyMs         *int                   `json:"latency_ms,omitempty"`
	ResponseSnippet   *string                `json:"response_snippet,omitempty"`
	ErrorKind         *string                `json:"error_kind,omitempty"`
	ResponseHeaders   map[string]interface{} `json:"response_headers,omitempty"`
	CreatedAt         time.Time              `json:"created_at"`
	SubscriptionTopic *string                `json:"subscription_topic,omitempty"`
	EndpointURL       *string                `json:"endpoint_url,omitempty"`
}

type EventDeliveryHistoryResponse struct {
	EventID  string                     `json:"event_id"`
	Attempts []EventDeliveryHistoryItem `json:"attempts"`
}

type DeliveryStats struct {
	TenantID            string    `json:"tenant_id"`
	TotalAttempts       int64     `json:"total_attempts"`
	UniqueEvents        int64     `json:"unique_events"`
	SuccessfulAttempts  int64     `json:"successful_attempts"`
	FailedAttempts      int64     `json:"failed_attempts"`
	SuccessRate         float64   `json:"success_rate"`
	FailureRate         float64   `json:"failure_rate"`
	AvgLatencyMs        *float64  `json:"avg_latency_ms,omitempty"`
	MinLatencyMs        *int      `json:"min_latency_ms,omitempty"`
	MaxLatencyMs        *int      `json:"max_latency_ms,omitempty"`
	UniqueEndpoints     int64     `json:"unique_endpoints"`
	UniqueSubscriptions int64     `json:"unique_subscriptions"`
	Since               time.Time `json:"since"`
	Until               time.Time `json:"until"`
	GeneratedAt         time.Time `json:"generated_at"`
}

type DLQItemResponse struct {
	ID                string    `json:"id"`
	TenantID          string    `json:"tenant_id"`
	EventID           string    `json:"event_id"`
	SubscriptionID    string    `json:"subscription_id"`
	EndpointID        string    `json:"endpoint_id"`
	Reason            string    `json:"reason"`
	ErrorDetail       *string   `json:"error_detail,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	EventType         *string   `json:"event_type,omitempty"`
	EventSource       *string   `json:"event_source,omitempty"`
	SubscriptionTopic *string   `json:"subscription_topic,omitempty"`
	EndpointURL       *string   `json:"endpoint_url,omitempty"`
}

type ListDLQItemsResponse struct {
	Items      []DLQItemResponse `json:"items"`
	TotalCount int               `json:"total_count"`
	Limit      int               `json:"limit"`
	Offset     int               `json:"offset"`
}
