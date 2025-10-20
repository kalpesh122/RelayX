package http

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/relayx/internal/api/auth"
	"github.com/relayx/internal/ingest"
	"github.com/relayx/pkg/types"
)

// IngestEventRequest represents the request payload for event ingestion
type IngestEventRequest struct {
	Type    string          `json:"type" binding:"required"`
	Source  string          `json:"source,omitempty"`
	Payload json.RawMessage `json:"payload" binding:"required"`
}

// IngestEventResponse represents the response for event ingestion
type IngestEventResponse struct {
	EventID    string    `json:"event_id"`
	Status     string    `json:"status"`
	ReceivedAt time.Time `json:"received_at"`
}

// handleIngestEvent handles POST /v1/events
func (s *Server) handleIngestEvent(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	// Parse request
	var req IngestEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_PAYLOAD",
				"message": "Invalid request payload",
				"details": map[string]string{"validation": err.Error()},
			},
		})
		return
	}

	// Validate payload size
	if int64(len(req.Payload)) > s.config.EventMaxSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_PAYLOAD_TOO_LARGE",
				"message": "Event payload exceeds maximum size",
				"details": map[string]interface{}{
					"max_size":    s.config.EventMaxSize,
					"actual_size": len(req.Payload),
				},
			},
		})
		return
	}

	// Get idempotency key
	idempotencyKey := c.GetHeader("Idempotency-Key")

	// Create event
	event := &types.Event{
		ID:       types.NewEventID(),
		TenantID: tenantID,
		Type:     req.Type,
		Source:   req.Source,
		Payload:  req.Payload,
	}

	if idempotencyKey != "" {
		event.IdempotencyKey = &idempotencyKey
	}

	// Ingest event
	result, err := s.ingest.IngestEvent(c.Request.Context(), event)
	if err != nil {
		// Handle specific errors
		switch err.Error() {
		case "idempotency conflict":
			c.JSON(http.StatusConflict, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_IDEMPOTENCY_CONFLICT",
					"message": "Event with same idempotency key already exists with different payload",
					"details": map[string]interface{}{
						"existing_event_id": result.EventID, // May be provided by service
					},
				},
			})
			return
		default:
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_INTERNAL",
					"message": "Failed to process event",
				},
			})
			return
		}
	}

	// Return success response
	c.JSON(http.StatusAccepted, IngestEventResponse{
		EventID:    result.EventID,
		Status:     "queued",
		ReceivedAt: result.ReceivedAt,
	})
}

// handleGetEvent handles GET /v1/events/:id
func (s *Server) handleGetEvent(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	eventID := c.Param("id")
	if eventID == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_PARAM",
				"message": "Event ID is required",
			},
		})
		return
	}

	// Get event
	event, err := s.ingest.GetEvent(c.Request.Context(), tenantID, eventID)
	if err != nil {
		if err.Error() == "event not found" {
			c.JSON(http.StatusNotFound, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_NOT_FOUND",
					"message": "Event not found",
				},
			})
			return
		}

		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Failed to retrieve event",
			},
		})
		return
	}

	c.JSON(http.StatusOK, event)
}

// ListEventsResponse represents the response for listing events
type ListEventsResponse struct {
	Items      []*types.Event `json:"items"`
	NextCursor *string        `json:"next_cursor"`
	HasMore    bool           `json:"has_more"`
}

// handleListEvents handles GET /v1/events
func (s *Server) handleListEvents(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	// Parse query parameters
	var query ingest.ListEventsQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_QUERY",
				"message": "Invalid query parameters",
				"details": map[string]string{"validation": err.Error()},
			},
		})
		return
	}

	// Set defaults
	if query.Limit <= 0 || query.Limit > 1000 {
		query.Limit = 100
	}
	if query.Until.IsZero() {
		query.Until = time.Now()
	}
	if query.Since.IsZero() {
		query.Since = query.Until.Add(-24 * time.Hour) // Default to last 24 hours
	}

	// List events
	events, nextCursor, err := s.ingest.ListEvents(c.Request.Context(), tenantID, &query)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Failed to list events",
			},
		})
		return
	}

	response := ListEventsResponse{
		Items:   events,
		HasMore: nextCursor != nil,
	}

	if nextCursor != nil {
		response.NextCursor = nextCursor
	}

	c.JSON(http.StatusOK, response)
}

// handleCreateAPIKey handles POST /v1/apikeys
func (s *Server) handleCreateAPIKey(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	// Parse request
	var req struct {
		Scopes []string `json:"scopes" binding:"required"`
		Name   string   `json:"name"`
	}

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_PAYLOAD",
				"message": "Invalid request payload",
				"details": map[string]string{"validation": err.Error()},
			},
		})
		return
	}

	// Validate scopes
	if err := auth.ValidateScopes(req.Scopes); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_SCOPES",
				"message": "Invalid scopes provided",
				"details": map[string]string{"validation": err.Error()},
			},
		})
		return
	}

	// Create API key
	key, secret, err := s.authService.CreateAPIKey(c.Request.Context(), tenantID, req.Scopes, req.Name)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Failed to create API key",
			},
		})
		return
	}

	// Return key info with secret (only time it's exposed)
	response := map[string]interface{}{
		"id":         key.ID,
		"prefix":     key.Prefix,
		"secret":     secret, // Only returned on creation
		"scopes":     key.Scopes,
		"name":       key.Name,
		"created_at": key.CreatedAt,
	}

	c.JSON(http.StatusCreated, response)
}

// handleListAPIKeys handles GET /v1/apikeys
func (s *Server) handleListAPIKeys(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	// List API keys
	keys, err := s.authService.ListAPIKeys(c.Request.Context(), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Failed to list API keys",
			},
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"items": keys,
	})
}

// handleRevokeAPIKey handles DELETE /v1/apikeys/:id
func (s *Server) handleRevokeAPIKey(c *gin.Context) {
	tenantID, exists := auth.GetTenantID(c)
	if !exists {
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Tenant context missing",
			},
		})
		return
	}

	keyID := c.Param("id")
	if keyID == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INVALID_PARAM",
				"message": "API key ID is required",
			},
		})
		return
	}

	// Revoke API key
	if err := s.authService.RevokeAPIKey(c.Request.Context(), tenantID, keyID); err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{
				"error": map[string]interface{}{
					"code":    "ERR_NOT_FOUND",
					"message": "API key not found",
				},
			})
			return
		}

		c.JSON(http.StatusInternalServerError, gin.H{
			"error": map[string]interface{}{
				"code":    "ERR_INTERNAL",
				"message": "Failed to revoke API key",
			},
		})
		return
	}

	c.JSON(http.StatusNoContent, nil)
}
