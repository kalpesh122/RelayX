package websocket

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/relayx/internal/observability"
	"github.com/relayx/pkg/filters"
	"github.com/relayx/pkg/types"
)

// Client represents a WebSocket client connection
type Client struct {
	// Connection details
	ID         string
	TenantID   string
	Topics     []string
	EventTypes []string
	Filters    []types.FilterSpec

	// WebSocket connection
	conn   *websocket.Conn
	connMu sync.RWMutex

	// Communication channels
	send chan *WebSocketMessage
	hub  *Hub

	// Connection parameters
	params *ConnectionParams

	// Filter engine for client-side filtering
	filterEngine *filters.Engine

	// Connection state
	connected    bool
	lastPingTime time.Time
	lastPongTime time.Time
	connectedAt  time.Time

	// Configuration
	config *ServerConfig

	// Lifecycle management
	stopCh chan struct{}
	once   sync.Once
}

// NewClient creates a new WebSocket client
func NewClient(hub *Hub, conn *websocket.Conn, params *ConnectionParams, config *ServerConfig) *Client {
	client := &Client{
		ID:           generateClientID(),
		TenantID:     params.TenantID,
		Topics:       params.Topics,
		EventTypes:   params.EventTypes,
		Filters:      params.Filters,
		conn:         conn,
		send:         make(chan *WebSocketMessage, config.BufferSize),
		hub:          hub,
		params:       params,
		filterEngine: filters.NewEngine(),
		connected:    true,
		connectedAt:  time.Now(),
		lastPongTime: time.Now(),
		config:       config,
		stopCh:       make(chan struct{}),
	}

	// Configure WebSocket connection
	client.conn.SetReadLimit(config.MaxMessageSize)
	client.conn.SetReadDeadline(time.Now().Add(config.PongTimeout))
	client.conn.SetPongHandler(client.handlePong)

	return client
}

// ReadPump handles reading messages from the WebSocket connection
func (c *Client) ReadPump() {
	defer func() {
		c.Close()
		c.hub.Unregister(c)
	}()

	logger := observability.GetLogger(c.getLogContext())

	for {
		select {
		case <-c.stopCh:
			return
		default:
		}

		// Set read deadline
		c.conn.SetReadDeadline(time.Now().Add(c.config.PongTimeout))

		// Read message
		_, messageBytes, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				logger.Error("WebSocket read error", "error", err)
			}
			return
		}

		// Parse message
		var message WebSocketMessage
		if err := json.Unmarshal(messageBytes, &message); err != nil {
			logger.Error("Failed to parse WebSocket message", "error", err)
			c.sendError("Invalid message format")
			continue
		}

		// Handle message
		c.handleIncomingMessage(&message)
	}
}

// WritePump handles writing messages to the WebSocket connection
func (c *Client) WritePump() {
	ticker := time.NewTicker(c.config.PingInterval)
	defer func() {
		ticker.Stop()
		c.Close()
	}()

	logger := observability.GetLogger(c.getLogContext())

	for {
		select {
		case message, ok := <-c.send:
			// Set write deadline
			c.conn.SetWriteDeadline(time.Now().Add(c.config.WriteTimeout))

			if !ok {
				// Channel closed, send close message
				c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}

			// Send message
			if err := c.writeMessage(message); err != nil {
				logger.Error("Failed to write WebSocket message", "error", err)
				return
			}

		case <-ticker.C:
			// Send ping
			c.conn.SetWriteDeadline(time.Now().Add(c.config.WriteTimeout))
			if err := c.sendPing(); err != nil {
				logger.Error("Failed to send ping", "error", err)
				return
			}

		case <-c.stopCh:
			return
		}
	}
}

// writeMessage writes a message to the WebSocket connection
func (c *Client) writeMessage(message *WebSocketMessage) error {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if !c.connected {
		return websocket.ErrCloseSent
	}

	messageBytes, err := json.Marshal(message)
	if err != nil {
		return err
	}

	return c.conn.WriteMessage(websocket.TextMessage, messageBytes)
}

// sendPing sends a ping message
func (c *Client) sendPing() error {
	c.connMu.Lock()
	defer c.connMu.Unlock()

	if !c.connected {
		return websocket.ErrCloseSent
	}

	c.lastPingTime = time.Now()
	return c.conn.WriteMessage(websocket.PingMessage, nil)
}

// handlePong handles pong responses
func (c *Client) handlePong(data string) error {
	c.lastPongTime = time.Now()
	c.conn.SetReadDeadline(time.Now().Add(c.config.PongTimeout))
	return nil
}

// handleIncomingMessage handles messages from the client
func (c *Client) handleIncomingMessage(message *WebSocketMessage) {
	logger := observability.GetLogger(c.getLogContext())

	switch message.Type {
	case "ping":
		// Respond with pong
		pongMessage := CreatePongMessage()
		select {
		case c.send <- pongMessage:
		default:
			logger.Warn("Failed to send pong - channel full")
		}

	case "pong":
		// Update pong time (already handled by SetPongHandler)
		logger.Debug("Received pong from client")

	case "subscribe":
		// Handle topic subscription changes
		c.handleSubscriptionChange(message)

	case "unsubscribe":
		// Handle topic unsubscription
		c.handleUnsubscriptionChange(message)

	default:
		logger.Warn("Received unknown message type", "type", message.Type)
		c.sendError("Unknown message type: " + message.Type)
	}
}

// handleSubscriptionChange handles topic subscription changes
func (c *Client) handleSubscriptionChange(message *WebSocketMessage) {
	logger := observability.GetLogger(c.getLogContext())

	// Parse topic from message
	if message.Topic == "" {
		c.sendError("Topic required for subscription")
		return
	}

	// Check if already subscribed
	for _, topic := range c.Topics {
		if topic == message.Topic {
			c.sendInfo("Already subscribed to topic: " + message.Topic)
			return
		}
	}

	// Add topic to subscription list
	c.Topics = append(c.Topics, message.Topic)

	logger.Info("Client subscribed to topic",
		"client_id", c.ID,
		"topic", message.Topic,
	)

	c.sendInfo("Subscribed to topic: " + message.Topic)
}

// handleUnsubscriptionChange handles topic unsubscription
func (c *Client) handleUnsubscriptionChange(message *WebSocketMessage) {
	logger := observability.GetLogger(c.getLogContext())

	if message.Topic == "" {
		c.sendError("Topic required for unsubscription")
		return
	}

	// Remove topic from subscription list
	for i, topic := range c.Topics {
		if topic == message.Topic {
			c.Topics = append(c.Topics[:i], c.Topics[i+1:]...)
			logger.Info("Client unsubscribed from topic",
				"client_id", c.ID,
				"topic", message.Topic,
			)
			c.sendInfo("Unsubscribed from topic: " + message.Topic)
			return
		}
	}

	c.sendError("Not subscribed to topic: " + message.Topic)
}

// IsSubscribedToTopic checks if the client is subscribed to a topic
func (c *Client) IsSubscribedToTopic(topic string) bool {
	for _, subscribedTopic := range c.Topics {
		if subscribedTopic == topic || subscribedTopic == "*" {
			return true
		}

		// Support wildcard matching (e.g., "user.*" matches "user.created")
		if strings.HasSuffix(subscribedTopic, "*") {
			prefix := subscribedTopic[:len(subscribedTopic)-1]
			if strings.HasPrefix(topic, prefix) {
				return true
			}
		}
	}
	return false
}

// ShouldReceiveMessage determines if the client should receive a message
func (c *Client) ShouldReceiveMessage(message *WebSocketMessage) bool {
	// Check event type filter
	if len(c.EventTypes) > 0 && message.EventType != "" {
		eventTypeMatch := false
		for _, eventType := range c.EventTypes {
			if eventType == message.EventType || eventType == "*" {
				eventTypeMatch = true
				break
			}

			// Support wildcard matching
			if strings.HasSuffix(eventType, "*") {
				prefix := eventType[:len(eventType)-1]
				if strings.HasPrefix(message.EventType, prefix) {
					eventTypeMatch = true
					break
				}
			}
		}

		if !eventTypeMatch {
			return false
		}
	}

	// Apply custom filters if any
	if len(c.Filters) > 0 && message.Payload != nil {
		// Create a mock event for filter evaluation
		mockEvent := &types.Event{
			ID:       message.EventID,
			Type:     message.EventType,
			Source:   message.Source,
			TenantID: message.TenantID,
		}

		// Convert payload to JSON for filter evaluation
		if payloadBytes, err := json.Marshal(message.Payload); err == nil {
			mockEvent.Payload = payloadBytes
		}

		// Apply all filters (AND logic)
		for _, filterSpec := range c.Filters {
			matches, err := c.filterEngine.Evaluate(mockEvent, &filterSpec)
			if err != nil || !matches {
				return false
			}
		}
	}

	return true
}

// IsConnected returns whether the client is connected
func (c *Client) IsConnected() bool {
	c.connMu.RLock()
	defer c.connMu.RUnlock()
	return c.connected
}

// GetConnectionInfo returns connection information
func (c *Client) GetConnectionInfo() map[string]interface{} {
	c.connMu.RLock()
	defer c.connMu.RUnlock()

	return map[string]interface{}{
		"id":           c.ID,
		"tenant_id":    c.TenantID,
		"topics":       c.Topics,
		"event_types":  c.EventTypes,
		"connected":    c.connected,
		"connected_at": c.connectedAt.Unix(),
		"last_ping":    c.lastPingTime.Unix(),
		"last_pong":    c.lastPongTime.Unix(),
		"client_ip":    c.params.ClientIP,
		"user_agent":   c.params.UserAgent,
	}
}

// Close closes the WebSocket connection
func (c *Client) Close() {
	c.once.Do(func() {
		c.connMu.Lock()
		defer c.connMu.Unlock()

		if c.connected {
			c.connected = false
			close(c.stopCh)
			close(c.send)
			c.conn.Close()

			logger := observability.GetLogger(c.getLogContext())
			logger.Info("WebSocket client connection closed",
				"client_id", c.ID,
				"duration", time.Since(c.connectedAt),
			)
		}
	})
}

// sendError sends an error message to the client
func (c *Client) sendError(error string) {
	message := CreateErrorMessage(error)
	select {
	case c.send <- message:
	default:
		// Channel full, ignore
	}
}

// sendInfo sends an info message to the client
func (c *Client) sendInfo(info string) {
	message := CreateInfoMessage(info)
	select {
	case c.send <- message:
	default:
		// Channel full, ignore
	}
}

// getLogContext creates a context for logging
func (c *Client) getLogContext() context.Context {
	ctx := context.Background()
	ctx = context.WithValue(ctx, "client_id", c.ID)
	ctx = context.WithValue(ctx, "tenant_id", c.TenantID)
	ctx = context.WithValue(ctx, "remote_ip", c.params.ClientIP)
	return ctx
}

// generateClientID generates a unique client ID
func generateClientID() string {
	return types.NewULID().String()
}

// ClientManager manages WebSocket client lifecycles and health checks
type ClientManager struct {
	clients map[string]*Client
	mu      sync.RWMutex
}

// NewClientManager creates a new client manager
func NewClientManager() *ClientManager {
	return &ClientManager{
		clients: make(map[string]*Client),
	}
}

// AddClient adds a client to the manager
func (cm *ClientManager) AddClient(client *Client) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.clients[client.ID] = client
}

// RemoveClient removes a client from the manager
func (cm *ClientManager) RemoveClient(clientID string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	delete(cm.clients, clientID)
}

// GetClient returns a client by ID
func (cm *ClientManager) GetClient(clientID string) (*Client, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	client, exists := cm.clients[clientID]
	return client, exists
}

// GetClientsByTenant returns all clients for a tenant
func (cm *ClientManager) GetClientsByTenant(tenantID string) []*Client {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var tenantClients []*Client
	for _, client := range cm.clients {
		if client.TenantID == tenantID {
			tenantClients = append(tenantClients, client)
		}
	}
	return tenantClients
}

// GetAllClients returns all clients
func (cm *ClientManager) GetAllClients() []*Client {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	clients := make([]*Client, 0, len(cm.clients))
	for _, client := range cm.clients {
		clients = append(clients, client)
	}
	return clients
}

// PerformHealthCheck checks client health and removes unhealthy ones
func (cm *ClientManager) PerformHealthCheck() []*Client {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	var unhealthyClients []*Client
	now := time.Now()

	for clientID, client := range cm.clients {
		// Check if client is still connected
		if !client.IsConnected() {
			unhealthyClients = append(unhealthyClients, client)
			delete(cm.clients, clientID)
			continue
		}

		// Check if pong timeout exceeded
		if now.Sub(client.lastPongTime) > client.config.PongTimeout*2 {
			unhealthyClients = append(unhealthyClients, client)
			delete(cm.clients, clientID)
		}
	}

	return unhealthyClients
}
