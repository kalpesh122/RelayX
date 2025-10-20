package websocket

import (
	"context"
	"sync"
	"time"

	"github.com/relayx/internal/observability"
)

// BackpressureManager handles backpressure control for WebSocket clients
type BackpressureManager struct {
	clients   map[string]*ClientBackpressureState
	clientsMu sync.RWMutex
	config    *BackpressureConfig

	// Metrics
	metrics *BackpressureMetrics
}

// BackpressureConfig contains backpressure configuration
type BackpressureConfig struct {
	// Thresholds
	HighWaterMark     int `json:"high_water_mark"`    // Messages in queue
	LowWaterMark      int `json:"low_water_mark"`     // Resume threshold
	CriticalThreshold int `json:"critical_threshold"` // Disconnect threshold

	// Time windows
	MonitoringInterval time.Duration `json:"monitoring_interval"`
	ThrottleWindow     time.Duration `json:"throttle_window"`
	BurstWindow        time.Duration `json:"burst_window"`

	// Rate limits
	MaxMessagesPerSecond int `json:"max_messages_per_second"`
	BurstSize            int `json:"burst_size"`

	// Strategies
	DropStrategy     DropStrategy     `json:"drop_strategy"`
	ThrottleStrategy ThrottleStrategy `json:"throttle_strategy"`

	// Client limits
	MaxClientQueueSize int           `json:"max_client_queue_size"`
	ClientTimeout      time.Duration `json:"client_timeout"`
}

// DropStrategy defines how messages are dropped under backpressure
type DropStrategy string

const (
	DropStrategyOldest   DropStrategy = "oldest"   // Drop oldest messages
	DropStrategyNewest   DropStrategy = "newest"   // Drop newest messages
	DropStrategyRandom   DropStrategy = "random"   // Drop random messages
	DropStrategyPriority DropStrategy = "priority" // Drop by priority
)

// ThrottleStrategy defines how clients are throttled under backpressure
type ThrottleStrategy string

const (
	ThrottleStrategyDelay    ThrottleStrategy = "delay"    // Add delays
	ThrottleStrategyAdaptive ThrottleStrategy = "adaptive" // Adaptive rate limiting
	ThrottleStrategyPriority ThrottleStrategy = "priority" // Priority-based throttling
)

// DefaultBackpressureConfig returns default backpressure configuration
func DefaultBackpressureConfig() *BackpressureConfig {
	return &BackpressureConfig{
		HighWaterMark:        200,
		LowWaterMark:         50,
		CriticalThreshold:    500,
		MonitoringInterval:   1 * time.Second,
		ThrottleWindow:       10 * time.Second,
		BurstWindow:          5 * time.Second,
		MaxMessagesPerSecond: 100,
		BurstSize:            50,
		DropStrategy:         DropStrategyOldest,
		ThrottleStrategy:     ThrottleStrategyAdaptive,
		MaxClientQueueSize:   256,
		ClientTimeout:        30 * time.Second,
	}
}

// NewBackpressureManager creates a new backpressure manager
func NewBackpressureManager(config *BackpressureConfig) *BackpressureManager {
	if config == nil {
		config = DefaultBackpressureConfig()
	}

	bpm := &BackpressureManager{
		clients: make(map[string]*ClientBackpressureState),
		config:  config,
		metrics: NewBackpressureMetrics(),
	}

	return bpm
}

// RegisterClient registers a client for backpressure monitoring
func (bpm *BackpressureManager) RegisterClient(client *Client) {
	bpm.clientsMu.Lock()
	defer bpm.clientsMu.Unlock()

	state := &ClientBackpressureState{
		ClientID:        client.ID,
		TenantID:        client.TenantID,
		Status:          BackpressureStatusNormal,
		QueueSize:       0,
		MessagesSent:    0,
		MessagesDropped: 0,
		LastActivity:    time.Now(),
		RateLimit:       NewRateLimit(bpm.config.MaxMessagesPerSecond, bpm.config.BurstSize),
		CreatedAt:       time.Now(),
	}

	bpm.clients[client.ID] = state
}

// UnregisterClient removes a client from backpressure monitoring
func (bpm *BackpressureManager) UnregisterClient(clientID string) {
	bpm.clientsMu.Lock()
	defer bpm.clientsMu.Unlock()
	delete(bpm.clients, clientID)
}

// ShouldDropMessage determines if a message should be dropped for a client
func (bpm *BackpressureManager) ShouldDropMessage(clientID string, message *WebSocketMessage) (bool, string) {
	bpm.clientsMu.Lock()
	state, exists := bpm.clients[clientID]
	if !exists {
		bpm.clientsMu.Unlock()
		return false, ""
	}

	// Update queue size (estimated by buffered send channel)
	// In practice, you'd get this from the actual client
	state.QueueSize = len(state.RateLimit.tokens) // Simplified estimation
	state.LastActivity = time.Now()
	bpm.clientsMu.Unlock()

	// Check critical threshold
	if state.QueueSize >= bpm.config.CriticalThreshold {
		bpm.metrics.IncDroppedMessages(clientID, "critical_threshold")
		state.Status = BackpressureStatusCritical
		return true, "critical_threshold_exceeded"
	}

	// Check high water mark
	if state.QueueSize >= bpm.config.HighWaterMark {
		state.Status = BackpressureStatusThrottled

		// Apply drop strategy
		shouldDrop := bpm.applyDropStrategy(state, message)
		if shouldDrop {
			bpm.metrics.IncDroppedMessages(clientID, "high_water_mark")
			state.MessagesDropped++
			return true, "high_water_mark_exceeded"
		}
	}

	// Check rate limiting
	if !state.RateLimit.Allow() {
		bpm.metrics.IncDroppedMessages(clientID, "rate_limit")
		state.MessagesDropped++
		return true, "rate_limited"
	}

	// Message can be sent
	state.Status = BackpressureStatusNormal
	state.MessagesSent++
	return false, ""
}

// ShouldThrottleClient determines if a client should be throttled
func (bpm *BackpressureManager) ShouldThrottleClient(clientID string) (bool, time.Duration) {
	bpm.clientsMu.RLock()
	state, exists := bpm.clients[clientID]
	if !exists {
		bpm.clientsMu.RUnlock()
		return false, 0
	}
	bpm.clientsMu.RUnlock()

	switch state.Status {
	case BackpressureStatusThrottled:
		return true, bpm.calculateThrottleDelay(state)
	case BackpressureStatusCritical:
		return true, bpm.config.ThrottleWindow
	default:
		return false, 0
	}
}

// applyDropStrategy applies the configured drop strategy
func (bpm *BackpressureManager) applyDropStrategy(state *ClientBackpressureState, message *WebSocketMessage) bool {
	switch bpm.config.DropStrategy {
	case DropStrategyOldest:
		// Always drop (oldest would be in queue already)
		return true

	case DropStrategyNewest:
		// Drop the new message
		return true

	case DropStrategyRandom:
		// Random drop based on queue fullness
		fillRatio := float64(state.QueueSize) / float64(bpm.config.HighWaterMark)
		return fillRatio > 0.8 // Drop if >80% full

	case DropStrategyPriority:
		// Drop based on message priority (if implemented)
		return bpm.shouldDropByPriority(message)

	default:
		return true
	}
}

// shouldDropByPriority determines if a message should be dropped based on priority
func (bpm *BackpressureManager) shouldDropByPriority(message *WebSocketMessage) bool {
	// Priority order: error > ping/pong > info > event > catchup_event
	switch message.Type {
	case "error":
		return false // Never drop errors
	case "ping", "pong":
		return false // Never drop ping/pong
	case "info":
		return false // Keep info messages
	case "event":
		return true // Can drop events under pressure
	case "catchup_event":
		return true // Can drop catch-up events
	default:
		return true // Drop unknown message types
	}
}

// calculateThrottleDelay calculates throttling delay for a client
func (bpm *BackpressureManager) calculateThrottleDelay(state *ClientBackpressureState) time.Duration {
	switch bpm.config.ThrottleStrategy {
	case ThrottleStrategyDelay:
		// Fixed delay based on queue fullness
		fillRatio := float64(state.QueueSize) / float64(bpm.config.HighWaterMark)
		return time.Duration(fillRatio * float64(bpm.config.ThrottleWindow))

	case ThrottleStrategyAdaptive:
		// Adaptive delay based on client behavior
		if state.MessagesDropped > state.MessagesSent/2 {
			return bpm.config.ThrottleWindow // Longer delay for problematic clients
		}
		return bpm.config.ThrottleWindow / 2

	case ThrottleStrategyPriority:
		// Priority-based throttling (could consider tenant priority)
		return bpm.config.ThrottleWindow / 4 // Base delay

	default:
		return bpm.config.ThrottleWindow
	}
}

// GetClientStatus returns the backpressure status for a client
func (bpm *BackpressureManager) GetClientStatus(clientID string) *ClientBackpressureState {
	bpm.clientsMu.RLock()
	defer bpm.clientsMu.RUnlock()

	if state, exists := bpm.clients[clientID]; exists {
		// Return a copy to avoid race conditions
		stateCopy := *state
		return &stateCopy
	}
	return nil
}

// GetStats returns backpressure statistics
func (bpm *BackpressureManager) GetStats() *BackpressureStats {
	bpm.clientsMu.RLock()
	defer bpm.clientsMu.RUnlock()

	stats := &BackpressureStats{
		TotalClients:    len(bpm.clients),
		ClientsByStatus: make(map[BackpressureStatus]int),
		TotalDropped:    0,
		TotalSent:       0,
		CheckedAt:       time.Now(),
	}

	for _, state := range bpm.clients {
		stats.ClientsByStatus[state.Status]++
		stats.TotalDropped += state.MessagesDropped
		stats.TotalSent += state.MessagesSent
	}

	return stats
}

// StartMonitoring starts background monitoring of client backpressure
func (bpm *BackpressureManager) StartMonitoring(ctx context.Context) {
	ticker := time.NewTicker(bpm.config.MonitoringInterval)
	defer ticker.Stop()

	logger := observability.GetLogger(ctx)

	for {
		select {
		case <-ticker.C:
			bpm.performMonitoring(ctx)

		case <-ctx.Done():
			logger.Info("Backpressure monitoring stopped")
			return
		}
	}
}

// performMonitoring performs a monitoring cycle
func (bpm *BackpressureManager) performMonitoring(ctx context.Context) {
	bpm.clientsMu.Lock()
	defer bpm.clientsMu.Unlock()

	logger := observability.GetLogger(ctx)
	now := time.Now()

	// Clean up inactive clients and update status
	for clientID, state := range bpm.clients {
		// Check for inactive clients
		if now.Sub(state.LastActivity) > bpm.config.ClientTimeout {
			delete(bpm.clients, clientID)
			continue
		}

		// Update status based on current queue size
		if state.QueueSize < bpm.config.LowWaterMark {
			state.Status = BackpressureStatusNormal
		} else if state.QueueSize >= bpm.config.CriticalThreshold {
			state.Status = BackpressureStatusCritical
		} else if state.QueueSize >= bpm.config.HighWaterMark {
			state.Status = BackpressureStatusThrottled
		}

		// Reset rate limiter if needed
		state.RateLimit.Refill()
	}

	// Log statistics
	stats := bpm.GetStats()
	if stats.ClientsByStatus[BackpressureStatusThrottled] > 0 ||
		stats.ClientsByStatus[BackpressureStatusCritical] > 0 {
		logger.Warn("Clients experiencing backpressure",
			"throttled", stats.ClientsByStatus[BackpressureStatusThrottled],
			"critical", stats.ClientsByStatus[BackpressureStatusCritical],
			"total_dropped", stats.TotalDropped,
		)
	}
}

// ClientBackpressureState represents the backpressure state of a client
type ClientBackpressureState struct {
	ClientID        string             `json:"client_id"`
	TenantID        string             `json:"tenant_id"`
	Status          BackpressureStatus `json:"status"`
	QueueSize       int                `json:"queue_size"`
	MessagesSent    int64              `json:"messages_sent"`
	MessagesDropped int64              `json:"messages_dropped"`
	LastActivity    time.Time          `json:"last_activity"`
	RateLimit       *RateLimit         `json:"-"`
	CreatedAt       time.Time          `json:"created_at"`
}

// BackpressureStatus represents the backpressure status of a client
type BackpressureStatus string

const (
	BackpressureStatusNormal    BackpressureStatus = "normal"
	BackpressureStatusThrottled BackpressureStatus = "throttled"
	BackpressureStatusCritical  BackpressureStatus = "critical"
)

// BackpressureStats represents backpressure statistics
type BackpressureStats struct {
	TotalClients    int                        `json:"total_clients"`
	ClientsByStatus map[BackpressureStatus]int `json:"clients_by_status"`
	TotalDropped    int64                      `json:"total_dropped"`
	TotalSent       int64                      `json:"total_sent"`
	CheckedAt       time.Time                  `json:"checked_at"`
}

// RateLimit implements a simple token bucket rate limiter
type RateLimit struct {
	tokens     chan struct{}
	refillRate int
	maxTokens  int
	lastRefill time.Time
	mu         sync.Mutex
}

// NewRateLimit creates a new rate limiter
func NewRateLimit(rate, burst int) *RateLimit {
	rl := &RateLimit{
		tokens:     make(chan struct{}, burst),
		refillRate: rate,
		maxTokens:  burst,
		lastRefill: time.Now(),
	}

	// Fill initial tokens
	for i := 0; i < burst; i++ {
		rl.tokens <- struct{}{}
	}

	return rl
}

// Allow checks if an operation is allowed
func (rl *RateLimit) Allow() bool {
	select {
	case <-rl.tokens:
		return true
	default:
		return false
	}
}

// Refill refills tokens based on elapsed time
func (rl *RateLimit) Refill() {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	elapsed := now.Sub(rl.lastRefill)
	tokensToAdd := int(elapsed.Seconds()) * rl.refillRate

	if tokensToAdd > 0 {
		currentTokens := len(rl.tokens)
		maxToAdd := rl.maxTokens - currentTokens

		if tokensToAdd > maxToAdd {
			tokensToAdd = maxToAdd
		}

		for i := 0; i < tokensToAdd; i++ {
			select {
			case rl.tokens <- struct{}{}:
			default:
				break // Channel full
			}
		}

		rl.lastRefill = now
	}
}

// BackpressureMetrics tracks backpressure metrics
type BackpressureMetrics struct {
	droppedMessages map[string]map[string]int64 // client_id -> reason -> count
	mu              sync.RWMutex
}

// NewBackpressureMetrics creates new backpressure metrics
func NewBackpressureMetrics() *BackpressureMetrics {
	return &BackpressureMetrics{
		droppedMessages: make(map[string]map[string]int64),
	}
}

// IncDroppedMessages increments dropped message count
func (bm *BackpressureMetrics) IncDroppedMessages(clientID, reason string) {
	bm.mu.Lock()
	defer bm.mu.Unlock()

	if bm.droppedMessages[clientID] == nil {
		bm.droppedMessages[clientID] = make(map[string]int64)
	}
	bm.droppedMessages[clientID][reason]++
}

// GetDroppedMessages returns dropped message statistics
func (bm *BackpressureMetrics) GetDroppedMessages() map[string]map[string]int64 {
	bm.mu.RLock()
	defer bm.mu.RUnlock()

	// Return a deep copy
	result := make(map[string]map[string]int64)
	for clientID, reasons := range bm.droppedMessages {
		result[clientID] = make(map[string]int64)
		for reason, count := range reasons {
			result[clientID][reason] = count
		}
	}
	return result
}
