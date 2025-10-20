package websocket

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/pkg/types"
)

// CatchUpService handles catch-up functionality for WebSocket clients
type CatchUpService struct {
	db     *pg.DB
	config *CatchUpConfig
}

// CatchUpConfig contains catch-up service configuration
type CatchUpConfig struct {
	MaxCatchUpEvents int           `json:"max_catchup_events"`
	MaxCatchUpAge    time.Duration `json:"max_catchup_age"`
	CatchUpBatchSize int           `json:"catchup_batch_size"`
	CatchUpDelay     time.Duration `json:"catchup_delay"`
	EnableCatchUp    bool          `json:"enable_catchup"`
}

// DefaultCatchUpConfig returns default catch-up configuration
func DefaultCatchUpConfig() *CatchUpConfig {
	return &CatchUpConfig{
		MaxCatchUpEvents: 1000,
		MaxCatchUpAge:    24 * time.Hour,
		CatchUpBatchSize: 50,
		CatchUpDelay:     10 * time.Millisecond,
		EnableCatchUp:    true,
	}
}

// NewCatchUpService creates a new catch-up service
func NewCatchUpService(db *pg.DB, config *CatchUpConfig) *CatchUpService {
	if config == nil {
		config = DefaultCatchUpConfig()
	}

	return &CatchUpService{
		db:     db,
		config: config,
	}
}

// PerformCatchUp performs catch-up for a newly connected client
func (cs *CatchUpService) PerformCatchUp(ctx context.Context, client *Client) error {
	if !cs.config.EnableCatchUp {
		return nil
	}

	// Check if client requested catch-up
	if client.params.LastEventID == nil || *client.params.LastEventID == "" {
		return nil
	}

	logger := observability.GetLogger(ctx)
	logger.Info("Starting catch-up for WebSocket client",
		"client_id", client.ID,
		"last_event_id", *client.params.LastEventID,
		"tenant_id", client.TenantID,
	)

	// Get missed events
	events, err := cs.getMissedEvents(ctx, client.TenantID, *client.params.LastEventID, client.Topics)
	if err != nil {
		return fmt.Errorf("failed to get missed events: %w", err)
	}

	if len(events) == 0 {
		logger.Debug("No missed events found for catch-up", "client_id", client.ID)
		client.sendInfo("Catch-up complete - no missed events")
		return nil
	}

	// Send catch-up start message
	startMessage := &WebSocketMessage{
		Type:      "catchup_start",
		Message:   fmt.Sprintf("Starting catch-up: %d events", len(events)),
		Timestamp: time.Now().Unix(),
	}
	select {
	case client.send <- startMessage:
	case <-ctx.Done():
		return ctx.Err()
	}

	// Send events in batches
	totalSent := 0
	for i := 0; i < len(events); i += cs.config.CatchUpBatchSize {
		end := i + cs.config.CatchUpBatchSize
		if end > len(events) {
			end = len(events)
		}

		batch := events[i:end]
		for _, event := range batch {
			// Transform and send event
			if err := cs.sendCatchUpEvent(ctx, client, event); err != nil {
				logger.Error("Failed to send catch-up event", "error", err)
				continue
			}
			totalSent++
		}

		// Add delay between batches to avoid overwhelming the client
		if i+cs.config.CatchUpBatchSize < len(events) {
			select {
			case <-time.After(cs.config.CatchUpDelay):
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	// Send catch-up complete message
	completeMessage := &WebSocketMessage{
		Type:      "catchup_complete",
		Message:   fmt.Sprintf("Catch-up complete: %d events sent", totalSent),
		Timestamp: time.Now().Unix(),
	}
	select {
	case client.send <- completeMessage:
	case <-ctx.Done():
		return ctx.Err()
	}

	logger.Info("Catch-up completed for WebSocket client",
		"client_id", client.ID,
		"events_sent", totalSent,
	)

	return nil
}

// getMissedEvents retrieves events that occurred after the last event ID
func (cs *CatchUpService) getMissedEvents(ctx context.Context, tenantID, lastEventID string, topics []string) ([]*CatchUpEvent, error) {
	// Build query with topic filtering
	query := `
		WITH event_subscriptions AS (
			SELECT DISTINCT e.id, e.tenant_id, e.type, e.source, e.payload, 
			       e.idempotency_key, e.received_at,
			       s.id as subscription_id, s.topic, s.filters, s.transform
			FROM events e
			JOIN subscriptions s ON s.tenant_id = e.tenant_id
			WHERE e.tenant_id = $1
			  AND e.received_at > (
			      SELECT received_at FROM events WHERE id = $2
			  )
			  AND e.received_at >= $3
			  AND s.status = 'active'
			  AND s.sink_type = 'websocket'
			  AND ($4::text[] IS NULL OR s.topic = ANY($4))
			ORDER BY e.received_at ASC
			LIMIT $5
		)
		SELECT id, tenant_id, type, source, payload, idempotency_key, received_at,
		       subscription_id, topic, filters, transform
		FROM event_subscriptions
	`

	// Convert topics to PostgreSQL array format
	var topicArray interface{}
	if len(topics) > 0 {
		topicArray = topics
	}

	cutoffTime := time.Now().Add(-cs.config.MaxCatchUpAge)

	rows, err := cs.db.Pool().Query(ctx, query,
		tenantID, lastEventID, cutoffTime, topicArray, cs.config.MaxCatchUpEvents)
	if err != nil {
		return nil, fmt.Errorf("failed to query missed events: %w", err)
	}
	defer rows.Close()

	var events []*CatchUpEvent

	for rows.Next() {
		event := &CatchUpEvent{}

		err := rows.Scan(
			&event.ID,
			&event.TenantID,
			&event.Type,
			&event.Source,
			&event.Payload,
			&event.IdempotencyKey,
			&event.ReceivedAt,
			&event.SubscriptionID,
			&event.Topic,
			&event.Filters,
			&event.Transform,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan missed event: %w", err)
		}

		events = append(events, event)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating missed events: %w", err)
	}

	return events, nil
}

// sendCatchUpEvent sends a single catch-up event to the client
func (cs *CatchUpService) sendCatchUpEvent(ctx context.Context, client *Client, event *CatchUpEvent) error {
	// Create event for transformation
	wsEvent := &types.Event{
		ID:             event.ID,
		TenantID:       event.TenantID,
		Type:           event.Type,
		Source:         event.Source,
		Payload:        event.Payload,
		IdempotencyKey: &event.IdempotencyKey,
		ReceivedAt:     event.ReceivedAt,
	}

	// Create subscription for transformation
	subscription := &types.Subscription{
		ID:        event.SubscriptionID,
		TenantID:  event.TenantID,
		Topic:     event.Topic,
		Filters:   event.Filters,
		Transform: event.Transform,
	}

	// Transform event payload
	payload, err := cs.transformEventForCatchUp(ctx, wsEvent, subscription)
	if err != nil {
		return fmt.Errorf("failed to transform catch-up event: %w", err)
	}

	// Create WebSocket message
	wsMessage := &WebSocketMessage{
		Type:           "catchup_event",
		EventID:        event.ID,
		EventType:      event.Type,
		Source:         event.Source,
		TenantID:       event.TenantID,
		SubscriptionID: event.SubscriptionID,
		Topic:          event.Topic,
		Payload:        payload,
		Timestamp:      event.ReceivedAt.Unix(),
	}

	// Check if client should receive this event
	if !client.ShouldReceiveMessage(wsMessage) {
		return nil
	}

	// Send to client
	select {
	case client.send <- wsMessage:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	default:
		// Client send channel is full
		return fmt.Errorf("client send channel full")
	}
}

// transformEventForCatchUp transforms an event for catch-up delivery
func (cs *CatchUpService) transformEventForCatchUp(ctx context.Context, event *types.Event, subscription *types.Subscription) (map[string]interface{}, error) {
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
		// Note: This would use the transform engine from the WebSocket server
		// For now, we'll return the base event data
		// In a full implementation, you'd inject the transform engine here
	}

	return eventData, nil
}

// GetCatchUpStats returns statistics about catch-up operations
func (cs *CatchUpService) GetCatchUpStats(ctx context.Context, tenantID string, since time.Time) (*CatchUpStats, error) {
	query := `
		SELECT 
			COUNT(*) as total_events,
			COUNT(DISTINCT type) as unique_event_types,
			MIN(received_at) as oldest_event,
			MAX(received_at) as newest_event
		FROM events
		WHERE tenant_id = $1 AND received_at >= $2
	`

	stats := &CatchUpStats{
		TenantID:  tenantID,
		CheckedAt: time.Now(),
	}

	err := cs.db.Pool().QueryRow(ctx, query, tenantID, since).Scan(
		&stats.TotalEvents,
		&stats.UniqueEventTypes,
		&stats.OldestEvent,
		&stats.NewestEvent,
	)

	if err != nil {
		return nil, fmt.Errorf("failed to get catch-up stats: %w", err)
	}

	return stats, nil
}

// ValidateLastEventID validates that a last event ID exists and belongs to the tenant
func (cs *CatchUpService) ValidateLastEventID(ctx context.Context, tenantID, lastEventID string) (*time.Time, error) {
	query := `
		SELECT received_at 
		FROM events 
		WHERE id = $1 AND tenant_id = $2
	`

	var receivedAt time.Time
	err := cs.db.Pool().QueryRow(ctx, query, lastEventID, tenantID).Scan(&receivedAt)
	if err != nil {
		return nil, fmt.Errorf("invalid last_event_id: %w", err)
	}

	return &receivedAt, nil
}

// CatchUpEvent represents an event retrieved for catch-up
type CatchUpEvent struct {
	// Event fields
	ID             string    `db:"id"`
	TenantID       string    `db:"tenant_id"`
	Type           string    `db:"type"`
	Source         string    `db:"source"`
	Payload        []byte    `db:"payload"`
	IdempotencyKey string    `db:"idempotency_key"`
	ReceivedAt     time.Time `db:"received_at"`

	// Subscription fields for transformation
	SubscriptionID string `db:"subscription_id"`
	Topic          string `db:"topic"`
	Filters        []byte `db:"filters"`
	Transform      []byte `db:"transform"`
}

// CatchUpStats represents statistics about catch-up operations
type CatchUpStats struct {
	TenantID         string     `json:"tenant_id"`
	TotalEvents      int64      `json:"total_events"`
	UniqueEventTypes int        `json:"unique_event_types"`
	OldestEvent      *time.Time `json:"oldest_event,omitempty"`
	NewestEvent      *time.Time `json:"newest_event,omitempty"`
	CheckedAt        time.Time  `json:"checked_at"`
}

// CatchUpRequest represents a catch-up request
type CatchUpRequest struct {
	TenantID    string   `json:"tenant_id"`
	LastEventID string   `json:"last_event_id"`
	Topics      []string `json:"topics"`
	MaxEvents   *int     `json:"max_events,omitempty"`
}

// CatchUpResponse represents a catch-up response
type CatchUpResponse struct {
	Success     bool   `json:"success"`
	EventsSent  int    `json:"events_sent"`
	HasMore     bool   `json:"has_more"`
	LastEventID string `json:"last_event_id,omitempty"`
	Message     string `json:"message,omitempty"`
	Error       string `json:"error,omitempty"`
}
