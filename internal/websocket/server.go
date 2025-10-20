package websocket

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/relayx/internal/api/auth"
	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/internal/storage/redis"
	"github.com/relayx/pkg/filters"
	"github.com/relayx/pkg/transforms"
	"github.com/relayx/pkg/types"
)

// WebSocketServer manages WebSocket connections for real-time event streaming
type WebSocketServer struct {
	db              *pg.DB
	redis           *redis.Client
	authService     *auth.Service
	filterEngine    *filters.Engine
	transformEngine *transforms.Engine
	hub             *Hub
	config          *ServerConfig
	upgrader        websocket.Upgrader
}

// ServerConfig contains WebSocket server configuration
type ServerConfig struct {
	ReadTimeout       time.Duration `json:"read_timeout"`
	WriteTimeout      time.Duration `json:"write_timeout"`
	PingInterval      time.Duration `json:"ping_interval"`
	PongTimeout       time.Duration `json:"pong_timeout"`
	MaxMessageSize    int64         `json:"max_message_size"`
	BufferSize        int           `json:"buffer_size"`
	MaxConnections    int           `json:"max_connections"`
	AllowedOrigins    []string      `json:"allowed_origins"`
	EnableCompression bool          `json:"enable_compression"`
}

// DefaultServerConfig returns default WebSocket server configuration
func DefaultServerConfig() *ServerConfig {
	return &ServerConfig{
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      10 * time.Second,
		PingInterval:      30 * time.Second,
		PongTimeout:       5 * time.Second,
		MaxMessageSize:    32 * 1024, // 32KB
		BufferSize:        256,
		MaxConnections:    10000,
		AllowedOrigins:    []string{"*"}, // Configure appropriately for production
		EnableCompression: true,
	}
}

// NewWebSocketServer creates a new WebSocket server
func NewWebSocketServer(
	db *pg.DB,
	redis *redis.Client,
	authService *auth.Service,
	config *ServerConfig,
) *WebSocketServer {
	if config == nil {
		config = DefaultServerConfig()
	}

	server := &WebSocketServer{
		db:              db,
		redis:           redis,
		authService:     authService,
		filterEngine:    filters.NewEngine(),
		transformEngine: transforms.NewEngine(),
		hub:             NewHub(config),
		config:          config,
		upgrader: websocket.Upgrader{
			ReadBufferSize:    1024,
			WriteBufferSize:   1024,
			EnableCompression: config.EnableCompression,
			CheckOrigin:       createOriginChecker(config.AllowedOrigins),
		},
	}

	return server
}

// RegisterRoutes registers WebSocket routes with the Gin router
func (ws *WebSocketServer) RegisterRoutes(router gin.IRouter) {
	wsGroup := router.Group("/ws")
	{
		// WebSocket endpoint with tenant/topic routing
		// Format: /ws/connect?tenant_id=<id>&topics=<topic1,topic2>&last_event_id=<optional>
		wsGroup.GET("/connect", ws.handleWebSocketUpgrade)

		// WebSocket status and info endpoints
		wsGroup.GET("/info", ws.handleInfo)
		wsGroup.GET("/stats", ws.handleStats)
	}
}

// handleWebSocketUpgrade handles WebSocket upgrade requests
func (ws *WebSocketServer) handleWebSocketUpgrade(c *gin.Context) {
	logger := observability.GetLogger(c.Request.Context())

	// Authenticate the request
	tenantID, err := ws.authenticateConnection(c)
	if err != nil {
		logger.Error("WebSocket authentication failed", "error", err)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}

	// Parse connection parameters
	connParams, err := ws.parseConnectionParams(c, tenantID)
	if err != nil {
		logger.Error("Invalid connection parameters", "error", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Check if we've reached connection limit
	if ws.hub.GetConnectionCount() >= ws.config.MaxConnections {
		logger.Warn("WebSocket connection limit reached")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "connection limit reached"})
		return
	}

	// Upgrade to WebSocket
	conn, err := ws.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		logger.Error("WebSocket upgrade failed", "error", err)
		return
	}

	// Create and register client
	client := NewClient(ws.hub, conn, connParams, ws.config)
	ws.hub.Register(client)

	logger.Info("WebSocket client connected",
		"client_id", client.ID,
		"tenant_id", tenantID,
		"topics", connParams.Topics,
		"remote_addr", c.Request.RemoteAddr,
	)

	// Start client goroutines
	go client.WritePump()
	go client.ReadPump()
}

// authenticateConnection authenticates a WebSocket connection
func (ws *WebSocketServer) authenticateConnection(c *gin.Context) (string, error) {
	// Check for API key in header
	apiKey := c.GetHeader("Authorization")
	if apiKey == "" {
		// Check query parameter as fallback
		apiKey = c.Query("api_key")
	}

	if apiKey == "" {
		return "", fmt.Errorf("missing API key")
	}

	// Remove "Bearer " prefix if present
	if strings.HasPrefix(apiKey, "Bearer ") {
		apiKey = strings.TrimPrefix(apiKey, "Bearer ")
	}

	// Validate API key
	claims, err := ws.authService.ValidateAPIKey(c.Request.Context(), apiKey)
	if err != nil {
		return "", fmt.Errorf("invalid API key: %w", err)
	}

	// Check if key has read_events scope
	if !claims.HasScope("read_events") {
		return "", fmt.Errorf("insufficient permissions: read_events scope required")
	}

	return claims.TenantID, nil
}

// parseConnectionParams parses and validates WebSocket connection parameters
func (ws *WebSocketServer) parseConnectionParams(c *gin.Context, tenantID string) (*ConnectionParams, error) {
	params := &ConnectionParams{
		TenantID:  tenantID,
		ClientIP:  c.ClientIP(),
		UserAgent: c.GetHeader("User-Agent"),
	}

	// Parse topics (required)
	topicsStr := c.Query("topics")
	if topicsStr == "" {
		return nil, fmt.Errorf("topics parameter is required")
	}

	params.Topics = strings.Split(topicsStr, ",")
	for i, topic := range params.Topics {
		params.Topics[i] = strings.TrimSpace(topic)
		if params.Topics[i] == "" {
			return nil, fmt.Errorf("empty topic name not allowed")
		}
	}

	// Parse optional last_event_id for catch-up
	if lastEventID := c.Query("last_event_id"); lastEventID != "" {
		params.LastEventID = &lastEventID
	}

	// Parse optional event types filter
	if eventTypesStr := c.Query("event_types"); eventTypesStr != "" {
		params.EventTypes = strings.Split(eventTypesStr, ",")
		for i, eventType := range params.EventTypes {
			params.EventTypes[i] = strings.TrimSpace(eventType)
		}
	}

	// Parse optional custom filters
	if filtersStr := c.Query("filters"); filtersStr != "" {
		var filterSpecs []types.FilterSpec
		if err := json.Unmarshal([]byte(filtersStr), &filterSpecs); err != nil {
			return nil, fmt.Errorf("invalid filters JSON: %w", err)
		}
		params.Filters = filterSpecs
	}

	return params, nil
}

// handleInfo returns WebSocket server information
func (ws *WebSocketServer) handleInfo(c *gin.Context) {
	info := map[string]interface{}{
		"server_version":      "1.0.0",
		"websocket_version":   "13",
		"max_connections":     ws.config.MaxConnections,
		"current_connections": ws.hub.GetConnectionCount(),
		"ping_interval":       ws.config.PingInterval.String(),
		"max_message_size":    ws.config.MaxMessageSize,
		"supported_features": []string{
			"tenant_routing",
			"topic_filtering",
			"event_type_filtering",
			"custom_filters",
			"catch_up",
			"backpressure_control",
		},
	}

	c.JSON(http.StatusOK, info)
}

// handleStats returns WebSocket server statistics
func (ws *WebSocketServer) handleStats(c *gin.Context) {
	stats := ws.hub.GetStats()
	c.JSON(http.StatusOK, stats)
}

// Start starts the WebSocket server background processes
func (ws *WebSocketServer) Start(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Starting WebSocket server",
		"max_connections", ws.config.MaxConnections)

	return ws.hub.Start(ctx)
}

// Stop gracefully stops the WebSocket server
func (ws *WebSocketServer) Stop(ctx context.Context) error {
	logger := observability.GetLogger(ctx)
	logger.Info("Stopping WebSocket server")

	return ws.hub.Stop(ctx)
}

// PublishEvent publishes an event to WebSocket clients
func (ws *WebSocketServer) PublishEvent(ctx context.Context, event *types.Event, subscription *types.Subscription) error {
	logger := observability.GetLogger(ctx)

	// Transform event if subscription has transforms
	payload, err := ws.transformEventForWebSocket(ctx, event, subscription)
	if err != nil {
		logger.Error("Failed to transform event for WebSocket", "error", err)
		return fmt.Errorf("event transformation failed: %w", err)
	}

	// Create WebSocket message
	wsMessage := &WebSocketMessage{
		Type:           "event",
		EventID:        event.ID,
		EventType:      event.Type,
		Source:         event.Source,
		TenantID:       event.TenantID,
		SubscriptionID: subscription.ID,
		Topic:          subscription.Topic,
		Payload:        payload,
		Timestamp:      event.ReceivedAt.Unix(),
	}

	// Publish to hub for routing to clients
	ws.hub.PublishToTenant(event.TenantID, subscription.Topic, wsMessage)

	logger.Debug("Published event to WebSocket clients",
		"event_id", event.ID,
		"tenant_id", event.TenantID,
		"topic", subscription.Topic,
	)

	return nil
}

// transformEventForWebSocket transforms an event for WebSocket delivery
func (ws *WebSocketServer) transformEventForWebSocket(ctx context.Context, event *types.Event, subscription *types.Subscription) (map[string]interface{}, error) {
	// Start with base event data
	eventData := map[string]interface{}{
		"id":          event.ID,
		"type":        event.Type,
		"source":      event.Source,
		"received_at": event.ReceivedAt.Format(time.RFC3339),
	}

	// Parse payload if it's valid JSON
	if len(event.Payload) > 0 {
		var payload map[string]interface{}
		if err := json.Unmarshal(event.Payload, &payload); err == nil {
			eventData["data"] = payload
		} else {
			eventData["data"] = string(event.Payload)
		}
	}

	// Apply transformation if specified
	if subscription.Transform != nil && len(subscription.Transform) > 0 {
		var transformSpec types.TransformSpec
		if err := json.Unmarshal(subscription.Transform, &transformSpec); err != nil {
			return nil, fmt.Errorf("invalid transform spec: %w", err)
		}

		transformed, err := ws.transformEngine.PreviewTransform(event, &transformSpec)
		if err != nil {
			return nil, fmt.Errorf("transform failed: %w", err)
		}

		return transformed, nil
	}

	return eventData, nil
}

// createOriginChecker creates a WebSocket origin checker function
func createOriginChecker(allowedOrigins []string) func(*http.Request) bool {
	if len(allowedOrigins) == 1 && allowedOrigins[0] == "*" {
		return func(*http.Request) bool { return true }
	}

	originMap := make(map[string]bool)
	for _, origin := range allowedOrigins {
		originMap[origin] = true
	}

	return func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return originMap[origin]
	}
}

// ConnectionParams represents WebSocket connection parameters
type ConnectionParams struct {
	TenantID    string             `json:"tenant_id"`
	Topics      []string           `json:"topics"`
	EventTypes  []string           `json:"event_types,omitempty"`
	Filters     []types.FilterSpec `json:"filters,omitempty"`
	LastEventID *string            `json:"last_event_id,omitempty"`
	ClientIP    string             `json:"client_ip"`
	UserAgent   string             `json:"user_agent"`
}

// WebSocketMessage represents a message sent over WebSocket
type WebSocketMessage struct {
	Type           string                 `json:"type"`
	EventID        string                 `json:"event_id,omitempty"`
	EventType      string                 `json:"event_type,omitempty"`
	Source         string                 `json:"source,omitempty"`
	TenantID       string                 `json:"tenant_id,omitempty"`
	SubscriptionID string                 `json:"subscription_id,omitempty"`
	Topic          string                 `json:"topic,omitempty"`
	Payload        map[string]interface{} `json:"payload,omitempty"`
	Timestamp      int64                  `json:"timestamp,omitempty"`
	Error          string                 `json:"error,omitempty"`
	Message        string                 `json:"message,omitempty"`
}

// CreatePingMessage creates a ping message
func CreatePingMessage() *WebSocketMessage {
	return &WebSocketMessage{
		Type:      "ping",
		Timestamp: time.Now().Unix(),
	}
}

// CreatePongMessage creates a pong message
func CreatePongMessage() *WebSocketMessage {
	return &WebSocketMessage{
		Type:      "pong",
		Timestamp: time.Now().Unix(),
	}
}

// CreateErrorMessage creates an error message
func CreateErrorMessage(error string) *WebSocketMessage {
	return &WebSocketMessage{
		Type:      "error",
		Error:     error,
		Timestamp: time.Now().Unix(),
	}
}

// CreateInfoMessage creates an info message
func CreateInfoMessage(message string) *WebSocketMessage {
	return &WebSocketMessage{
		Type:      "info",
		Message:   message,
		Timestamp: time.Now().Unix(),
	}
}
