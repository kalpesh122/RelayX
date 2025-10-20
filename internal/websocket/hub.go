package websocket

import (
	"context"
	"sync"
	"time"

	"github.com/relayx/internal/observability"
)

// =============================================================================
// Hub Types
// =============================================================================

// Hub manages all WebSocket connections and message routing
type Hub struct {
	// Connection management
	clients    map[*Client]bool
	clientsMux sync.RWMutex

	// Tenant/topic routing
	tenantClients map[string][]*Client // tenant_id -> clients
	topicClients  map[string][]*Client // topic -> clients
	routingMux    sync.RWMutex

	// Communication channels
	register   chan *Client           // Client registration requests
	unregister chan *Client           // Client unregistration requests
	broadcast  chan *BroadcastMessage // Message broadcasting requests

	// Configuration and lifecycle
	config  *ServerConfig
	running bool
	stopCh  chan struct{}
	wg      sync.WaitGroup
}

// BroadcastMessage represents a message to be broadcast to multiple clients
type BroadcastMessage struct {
	TenantID string            // Target tenant
	Topic    string            // Target topic
	Message  *WebSocketMessage // Message to broadcast
}

// =============================================================================
// Hub Creation & Lifecycle
// =============================================================================

// NewHub creates a new WebSocket hub with the specified configuration
func NewHub(config *ServerConfig) *Hub {
	return &Hub{
		clients:       make(map[*Client]bool),
		tenantClients: make(map[string][]*Client),
		topicClients:  make(map[string][]*Client),
		register:      make(chan *Client, config.BufferSize),
		unregister:    make(chan *Client, config.BufferSize),
		broadcast:     make(chan *BroadcastMessage, config.BufferSize*10),
		config:        config,
		stopCh:        make(chan struct{}),
	}
}

// Start initializes and starts the hub's background processes
func (h *Hub) Start(ctx context.Context) error {
	logger := observability.GetLogger(ctx)

	if h.running {
		logger.Debug("Hub already running")
		return nil
	}

	h.running = true
	logger.Info("Starting WebSocket hub")

	// Start main hub event loop
	h.wg.Add(1)
	go h.run(ctx)

	// Start periodic cleanup routine
	h.wg.Add(1)
	go h.cleanupLoop(ctx)

	logger.Info("WebSocket hub started successfully")
	return nil
}

// Stop gracefully shuts down the hub and waits for cleanup
func (h *Hub) Stop(ctx context.Context) error {
	logger := observability.GetLogger(ctx)

	if !h.running {
		logger.Debug("Hub not running")
		return nil
	}

	logger.Info("Stopping WebSocket hub")
	h.running = false
	close(h.stopCh)

	// Wait for goroutines to finish with timeout
	done := make(chan struct{})
	go func() {
		h.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		logger.Info("WebSocket hub stopped gracefully")
	case <-time.After(10 * time.Second):
		logger.Warn("WebSocket hub stop timeout")
	case <-ctx.Done():
		logger.Warn("WebSocket hub stop cancelled")
	}

	return nil
}

// =============================================================================
// Main Event Loop
// =============================================================================

// run is the main hub event loop that processes all hub operations
func (h *Hub) run(ctx context.Context) {
	defer h.wg.Done()
	logger := observability.GetLogger(ctx)
	logger.Debug("Hub event loop started")

	for {
		select {
		case <-ctx.Done():
			logger.Debug("Hub context cancelled")
			return
		case <-h.stopCh:
			logger.Debug("Hub stop signal received")
			return
		case client := <-h.register:
			h.handleRegister(client)
		case client := <-h.unregister:
			h.handleUnregister(client)
		case message := <-h.broadcast:
			h.handleBroadcast(message)
		}
	}
}

// =============================================================================
// Client Management
// =============================================================================

// Register adds a new client to the hub
func (h *Hub) Register(client *Client) {
	h.register <- client
}

// Unregister removes a client from the hub
func (h *Hub) Unregister(client *Client) {
	h.unregister <- client
}

// handleRegister processes client registration
func (h *Hub) handleRegister(client *Client) {
	logger := observability.GetLogger(context.Background())

	// Add to global clients list
	h.clientsMux.Lock()
	h.clients[client] = true
	h.clientsMux.Unlock()

	// Add to tenant routing
	h.routingMux.Lock()
	if h.tenantClients[client.TenantID] == nil {
		h.tenantClients[client.TenantID] = make([]*Client, 0)
	}
	h.tenantClients[client.TenantID] = append(h.tenantClients[client.TenantID], client)
	h.routingMux.Unlock()

	// Add to topic routing for each subscribed topic
	h.routingMux.Lock()
	for _, topic := range client.Topics {
		if h.topicClients[topic] == nil {
			h.topicClients[topic] = make([]*Client, 0)
		}
		h.topicClients[topic] = append(h.topicClients[topic], client)
	}
	h.routingMux.Unlock()

	logger.Debug("Client registered",
		"client_id", client.ID,
		"tenant_id", client.TenantID,
		"topics", client.Topics,
		"total_clients", len(h.clients))
}

// handleUnregister processes client unregistration
func (h *Hub) handleUnregister(client *Client) {
	logger := observability.GetLogger(context.Background())

	// Remove from global clients list
	h.clientsMux.Lock()
	delete(h.clients, client)
	h.clientsMux.Unlock()

	// Remove from tenant routing
	h.routingMux.Lock()
	if clients, exists := h.tenantClients[client.TenantID]; exists {
		h.tenantClients[client.TenantID] = removeClientFromSlice(clients, client)
	}
	h.routingMux.Unlock()

	// Remove from topic routing
	h.routingMux.Lock()
	for _, topic := range client.Topics {
		if clients, exists := h.topicClients[topic]; exists {
			h.topicClients[topic] = removeClientFromSlice(clients, client)
		}
	}
	h.routingMux.Unlock()

	logger.Debug("Client unregistered",
		"client_id", client.ID,
		"tenant_id", client.TenantID,
		"total_clients", len(h.clients))
}

// removeClientFromSlice removes a client from a slice and returns the new slice
func removeClientFromSlice(clients []*Client, client *Client) []*Client {
	for i, c := range clients {
		if c == client {
			return append(clients[:i], clients[i+1:]...)
		}
	}
	return clients
}

// =============================================================================
// Message Broadcasting
// =============================================================================

// Broadcast sends a message to all clients matching the criteria
func (h *Hub) Broadcast(message *BroadcastMessage) {
	h.broadcast <- message
}

// PublishToTenant publishes a message to all clients of a specific tenant and topic
func (h *Hub) PublishToTenant(tenantID, topic string, message *WebSocketMessage) {
	broadcastMsg := &BroadcastMessage{
		TenantID: tenantID,
		Topic:    topic,
		Message:  message,
	}

	select {
	case h.broadcast <- broadcastMsg:
		// Message queued successfully
	default:
		// Channel is full, log warning
		logger := observability.GetLogger(context.Background())
		logger.Warn("WebSocket broadcast channel full - dropping message",
			"tenant_id", tenantID,
			"topic", topic,
			"event_id", message.EventID,
		)
	}
}

// handleBroadcast processes message broadcasting
func (h *Hub) handleBroadcast(message *BroadcastMessage) {
	logger := observability.GetLogger(context.Background())

	var targetClients []*Client

	// Determine target clients based on message criteria
	if message.TenantID != "" && message.Topic != "" {
		// Both tenant and topic specified - find intersection
		targetClients = h.getClientsByTenantAndTopic(message.TenantID, message.Topic)
	} else if message.TenantID != "" {
		// Only tenant specified
		targetClients = h.getClientsByTenant(message.TenantID)
	} else if message.Topic != "" {
		// Only topic specified
		targetClients = h.getClientsByTopic(message.Topic)
	} else {
		// No criteria - broadcast to all clients
		targetClients = h.getAllClients()
	}

	// Send message to target clients
	sentCount := 0
	for _, client := range targetClients {
		if client.IsConnected() {
			select {
			case client.send <- message.Message:
				sentCount++
			default:
				logger.Warn("Client send channel full - closing connection",
					"client_id", client.ID)
				go h.Unregister(client)
			}
		}
	}

	logger.Debug("Message broadcast completed",
		"tenant_id", message.TenantID,
		"topic", message.Topic,
		"target_clients", len(targetClients),
		"sent_count", sentCount)
}

// =============================================================================
// Client Lookup Methods
// =============================================================================

// getClientsByTenant returns all clients for a specific tenant
func (h *Hub) getClientsByTenant(tenantID string) []*Client {
	h.routingMux.RLock()
	defer h.routingMux.RUnlock()

	if clients, exists := h.tenantClients[tenantID]; exists {
		// Return a copy to avoid race conditions
		result := make([]*Client, len(clients))
		copy(result, clients)
		return result
	}
	return []*Client{}
}

// getClientsByTopic returns all clients subscribed to a specific topic
func (h *Hub) getClientsByTopic(topic string) []*Client {
	h.routingMux.RLock()
	defer h.routingMux.RUnlock()

	if clients, exists := h.topicClients[topic]; exists {
		// Return a copy to avoid race conditions
		result := make([]*Client, len(clients))
		copy(result, clients)
		return result
	}
	return []*Client{}
}

// getClientsByTenantAndTopic returns clients that match both tenant and topic
func (h *Hub) getClientsByTenantAndTopic(tenantID, topic string) []*Client {
	tenantClients := h.getClientsByTenant(tenantID)
	topicClients := h.getClientsByTopic(topic)

	// Find intersection
	clientMap := make(map[*Client]bool)
	for _, client := range tenantClients {
		clientMap[client] = true
	}

	var result []*Client
	for _, client := range topicClients {
		if clientMap[client] {
			result = append(result, client)
		}
	}

	return result
}

// getAllClients returns all connected clients
func (h *Hub) getAllClients() []*Client {
	h.clientsMux.RLock()
	defer h.clientsMux.RUnlock()

	result := make([]*Client, 0, len(h.clients))
	for client := range h.clients {
		result = append(result, client)
	}
	return result
}

// =============================================================================
// Statistics & Monitoring
// =============================================================================

// GetConnectionCount returns the current number of connections
func (h *Hub) GetConnectionCount() int {
	h.clientsMux.RLock()
	defer h.clientsMux.RUnlock()
	return len(h.clients)
}

// GetStats returns current hub statistics
func (h *Hub) GetStats() map[string]interface{} {
	h.clientsMux.RLock()
	h.routingMux.RLock()
	defer h.clientsMux.RUnlock()
	defer h.routingMux.RUnlock()

	stats := map[string]interface{}{
		"total_clients":     len(h.clients),
		"total_tenants":     len(h.tenantClients),
		"total_topics":      len(h.topicClients),
		"register_buffer":   len(h.register),
		"unregister_buffer": len(h.unregister),
		"broadcast_buffer":  len(h.broadcast),
		"running":           h.running,
	}

	// Add per-tenant client counts
	tenantStats := make(map[string]int)
	for tenantID, clients := range h.tenantClients {
		tenantStats[tenantID] = len(clients)
	}
	stats["tenant_clients"] = tenantStats

	// Add per-topic client counts
	topicStats := make(map[string]int)
	for topic, clients := range h.topicClients {
		topicStats[topic] = len(clients)
	}
	stats["topic_clients"] = topicStats

	return stats
}

// =============================================================================
// Cleanup & Maintenance
// =============================================================================

// cleanupLoop periodically cleans up disconnected clients
func (h *Hub) cleanupLoop(ctx context.Context) {
	defer h.wg.Done()
	logger := observability.GetLogger(ctx)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	logger.Debug("Hub cleanup loop started")

	for {
		select {
		case <-ctx.Done():
			logger.Debug("Hub cleanup loop context cancelled")
			return
		case <-h.stopCh:
			logger.Debug("Hub cleanup loop stop signal received")
			return
		case <-ticker.C:
			h.cleanupDisconnectedClients()
		}
	}
}

// cleanupDisconnectedClients removes clients that are no longer connected
func (h *Hub) cleanupDisconnectedClients() {
	logger := observability.GetLogger(context.Background())

	var disconnectedClients []*Client

	// Find disconnected clients
	h.clientsMux.RLock()
	for client := range h.clients {
		if !client.IsConnected() {
			disconnectedClients = append(disconnectedClients, client)
		}
	}
	h.clientsMux.RUnlock()

	// Unregister disconnected clients
	for _, client := range disconnectedClients {
		h.Unregister(client)
	}

	if len(disconnectedClients) > 0 {
		logger.Debug("Cleaned up disconnected clients",
			"count", len(disconnectedClients))
	}
}
