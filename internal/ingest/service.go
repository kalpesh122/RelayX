package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/internal/storage/redis"
	"github.com/relayx/pkg/types"
)

// Service handles event ingestion with idempotency, persistence, and scheduling
type Service struct {
	db    *pg.DB
	redis *redis.Client
}

// ListEventsQuery represents query parameters for listing events
type ListEventsQuery struct {
	Type   string    `form:"type"`
	Source string    `form:"source"`
	Since  time.Time `form:"since"`
	Until  time.Time `form:"until"`
	Limit  int       `form:"limit"`
	Cursor string    `form:"cursor"`
}

// NewService creates a new ingest service
func NewService(db *pg.DB, redisClient *redis.Client) *Service {
	return &Service{
		db:    db,
		redis: redisClient,
	}
}

// IngestResult represents the result of event ingestion
type IngestResult struct {
	EventID    string    `json:"event_id"`
	ReceivedAt time.Time `json:"received_at"`
	Duplicate  bool      `json:"duplicate,omitempty"`
}

// IngestEvent processes an incoming event with idempotency handling
func (s *Service) IngestEvent(ctx context.Context, event *types.Event) (*IngestResult, error) {
	ctx, span := observability.TraceEventOperation(ctx, "ingest.event", event.ID, event.Type)
	defer span.End()

	// Add event details to span
	observability.SetSpanAttributes(ctx,
		observability.AttrTenantID.String(event.TenantID),
		observability.AttrEventSize.Int(len(event.Payload)),
	)
	logger := observability.GetLogger(ctx)
	startTime := time.Now()

	// Set received timestamp
	event.ReceivedAt = startTime

	logger.Info("Ingesting event",
		"event_id", event.ID,
		"tenant_id", event.TenantID,
		"type", event.Type,
		"source", event.Source,
		"has_idempotency_key", event.IdempotencyKey != nil,
	)

	// Handle idempotency if key is provided
	if event.IdempotencyKey != nil {
		if result, err := s.handleIdempotency(ctx, event); err != nil {
			return nil, fmt.Errorf("idempotency check failed: %w", err)
		} else if result != nil {
			// Duplicate event detected
			logger.Info("Duplicate event detected",
				"event_id", event.ID,
				"idempotency_key", *event.IdempotencyKey,
				"existing_event_id", result.EventID,
			)
			return result, nil
		}
	}

	// Begin transaction
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Persist event
	if err := s.persistEvent(ctx, tx, event); err != nil {
		return nil, fmt.Errorf("failed to persist event: %w", err)
	}

	// Store idempotency mapping if key provided
	if event.IdempotencyKey != nil {
		if err := s.storeIdempotencyMapping(ctx, event); err != nil {
			logger.Error("Failed to store idempotency mapping", "error", err)
			// Don't fail the entire operation for idempotency storage issues
		}
	}

	// Seed scheduler tasks (find matching subscriptions)
	if err := s.seedSchedulerTasks(ctx, tx, event); err != nil {
		return nil, fmt.Errorf("failed to seed scheduler tasks: %w", err)
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit transaction: %w", err)
	}

	logger.Info("Event ingested successfully",
		"event_id", event.ID,
		"duration", time.Since(startTime),
	)

	return &IngestResult{
		EventID:    event.ID,
		ReceivedAt: event.ReceivedAt,
		Duplicate:  false,
	}, nil
}

// handleIdempotency checks for duplicate events using idempotency key
func (s *Service) handleIdempotency(ctx context.Context, event *types.Event) (*IngestResult, error) {
	if event.IdempotencyKey == nil {
		return nil, nil
	}

	// Create idempotency key with tenant scope
	idempotencyKey := fmt.Sprintf("idem:%s:%s", event.TenantID, *event.IdempotencyKey)

	// Create payload hash for conflict detection
	payloadHash := s.createPayloadHash(event.Type, event.Source, event.Payload)

	// Try to set idempotency key with payload hash (24-hour expiry)
	script := `
		local key = KEYS[1]
		local hash = ARGV[1]
		local event_id = ARGV[2]
		local ttl = tonumber(ARGV[3])
		
		local existing = redis.call('HMGET', key, 'hash', 'event_id')
		local existing_hash = existing[1]
		local existing_event_id = existing[2]
		
		if existing_hash then
			if existing_hash == hash then
				-- Same payload, return existing event ID
				return {1, existing_event_id}
			else
				-- Different payload, conflict
				return {0, existing_event_id}
			end
		else
			-- Store new idempotency record
			redis.call('HMSET', key, 'hash', hash, 'event_id', event_id)
			redis.call('EXPIRE', key, ttl)
			return {2}
		end
	`

	// Execute Lua script
	result, err := s.redis.Client().Eval(ctx, script, []string{idempotencyKey},
		payloadHash, event.ID, 86400).Result() // 24 hours

	if err != nil {
		return nil, fmt.Errorf("redis idempotency check failed: %w", err)
	}

	resultSlice, ok := result.([]interface{})
	if !ok || len(resultSlice) == 0 {
		return nil, fmt.Errorf("unexpected redis result format")
	}

	status := resultSlice[0].(int64)
	switch status {
	case 0:
		// Conflict - same key, different payload
		existingEventID := resultSlice[1].(string)
		return &IngestResult{EventID: existingEventID}, fmt.Errorf("idempotency conflict")
	case 1:
		// Duplicate - same key, same payload
		existingEventID := resultSlice[1].(string)
		return &IngestResult{
			EventID:    existingEventID,
			ReceivedAt: time.Now(), // We don't have the original timestamp in Redis
			Duplicate:  true,
		}, nil
	case 2:
		// New event
		return nil, nil
	default:
		return nil, fmt.Errorf("unexpected idempotency status: %d", status)
	}
}

// createPayloadHash creates a hash of the event payload for idempotency checking
func (s *Service) createPayloadHash(eventType, source string, payload json.RawMessage) string {
	hasher := sha256.New()
	hasher.Write([]byte(eventType))
	hasher.Write([]byte("|"))
	hasher.Write([]byte(source))
	hasher.Write([]byte("|"))
	hasher.Write(payload)
	return hex.EncodeToString(hasher.Sum(nil))[:16] // First 16 chars for brevity
}

// storeIdempotencyMapping stores the idempotency key mapping in the database
func (s *Service) storeIdempotencyMapping(ctx context.Context, event *types.Event) error {
	if event.IdempotencyKey == nil {
		return nil
	}

	query := `
		INSERT INTO idempotency_keys (tenant_id, key, event_id, created_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, key) DO NOTHING
	`

	_, err := s.db.Pool().Exec(ctx, query,
		event.TenantID, *event.IdempotencyKey, event.ID, event.ReceivedAt)

	return err
}

// persistEvent stores the event in the database
func (s *Service) persistEvent(ctx context.Context, tx pg.Tx, event *types.Event) error {
	query := `
		INSERT INTO events (id, tenant_id, type, source, payload, idempotency_key, received_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`

	_, err := tx.Exec(ctx, query,
		event.ID, event.TenantID, event.Type, event.Source,
		event.Payload, event.IdempotencyKey, event.ReceivedAt)

	return err
}

// seedSchedulerTasks creates delivery tasks for matching subscriptions
func (s *Service) seedSchedulerTasks(ctx context.Context, tx pg.Tx, event *types.Event) error {
	logger := observability.GetLogger(ctx)

	// Find all active subscriptions for this tenant
	query := `
		SELECT s.id, s.endpoint_id, s.event_types, s.filters, s.transform,
			   e.id, e.url
		FROM subscriptions s
		JOIN endpoints e ON s.endpoint_id = e.id
		WHERE s.tenant_id = $1 AND s.status = 'active' AND e.status = 'active'
	`

	rows, err := tx.Query(ctx, query, event.TenantID)
	if err != nil {
		return fmt.Errorf("failed to query subscriptions: %w", err)
	}
	defer rows.Close()

	tasksCreated := 0
	for rows.Next() {
		var subscription types.Subscription
		var endpoint types.Endpoint

		err := rows.Scan(
			&subscription.ID, &subscription.EndpointID, &subscription.EventTypes,
			&subscription.Filters, &subscription.Transform,
			&endpoint.ID, &endpoint.URL,
		)
		if err != nil {
			logger.Error("Failed to scan subscription", "error", err)
			continue
		}

		subscription.TenantID = event.TenantID
		endpoint.TenantID = event.TenantID

		// Check if event matches subscription
		if s.eventMatchesSubscription(ctx, event, &subscription) {
			// Create delivery task
			taskID := types.NewDeliveryTaskID()
			scheduledFor := time.Now() // Immediate delivery

			insertTaskQuery := `
				INSERT INTO delivery_tasks (id, tenant_id, event_id, subscription_id, endpoint_id, 
										   scheduled_for, attempt, status, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			`

			_, err = tx.Exec(ctx, insertTaskQuery,
				taskID, event.TenantID, event.ID, subscription.ID, endpoint.ID,
				scheduledFor, 0, "pending", time.Now())

			if err != nil {
				logger.Error("Failed to create delivery task",
					"error", err,
					"subscription_id", subscription.ID,
					"endpoint_id", endpoint.ID,
				)
				continue
			}

			tasksCreated++
			logger.Debug("Created delivery task",
				"task_id", taskID,
				"subscription_id", subscription.ID,
				"endpoint_id", endpoint.ID,
			)
		}
	}

	if err := rows.Err(); err != nil {
		return fmt.Errorf("error iterating subscriptions: %w", err)
	}

	logger.Info("Seeded scheduler tasks",
		"event_id", event.ID,
		"tasks_created", tasksCreated,
	)

	return nil
}

// eventMatchesSubscription checks if an event matches a subscription's filters
func (s *Service) eventMatchesSubscription(ctx context.Context, event *types.Event, subscription *types.Subscription) bool {
	// Check event type filter
	if len(subscription.EventTypes) > 0 {
		matched := false
		for _, eventType := range subscription.EventTypes {
			if eventType == "*" || eventType == event.Type {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	// Apply custom filters if present
	if subscription.Filters != nil && len(subscription.Filters) > 0 {
		// Create event data for filter evaluation
		eventData := map[string]interface{}{
			"type":   event.Type,
			"source": event.Source,
		}

		// Parse payload into event data
		if len(event.Payload) > 0 {
			var payload map[string]interface{}
			if err := json.Unmarshal(event.Payload, &payload); err == nil {
				eventData["data"] = payload
			}
		}

		// TODO: Use the filter engine from pkg/filters
		// For now, we'll accept all events that pass the event type filter
		// This will be implemented when we integrate the filter engine
		slog.Debug("Filter evaluation not yet implemented",
			"subscription_id", subscription.ID,
			"filter_count", len(subscription.Filters),
		)
	}

	return true
}

// GetEvent retrieves a single event by ID
func (s *Service) GetEvent(ctx context.Context, tenantID, eventID string) (*types.Event, error) {
	query := `
		SELECT id, tenant_id, type, source, payload, idempotency_key, received_at
		FROM events
		WHERE tenant_id = $1 AND id = $2
	`

	var event types.Event
	err := s.db.Pool().QueryRow(ctx, query, tenantID, eventID).Scan(
		&event.ID, &event.TenantID, &event.Type, &event.Source,
		&event.Payload, &event.IdempotencyKey, &event.ReceivedAt,
	)

	if err != nil {
		if err.Error() == "no rows in result set" {
			return nil, fmt.Errorf("event not found")
		}
		return nil, fmt.Errorf("failed to get event: %w", err)
	}

	return &event, nil
}

// ListEvents retrieves events with pagination and filtering
func (s *Service) ListEvents(ctx context.Context, tenantID string, query *ListEventsQuery) ([]*types.Event, *string, error) {
	// Build dynamic query based on filters
	sql := `
		SELECT id, tenant_id, type, source, payload, idempotency_key, received_at
		FROM events
		WHERE tenant_id = $1 AND received_at >= $2 AND received_at <= $3
	`
	args := []interface{}{tenantID, query.Since, query.Until}
	argIndex := 4

	// Add type filter
	if query.Type != "" {
		sql += fmt.Sprintf(" AND type = $%d", argIndex)
		args = append(args, query.Type)
		argIndex++
	}

	// Add source filter
	if query.Source != "" {
		sql += fmt.Sprintf(" AND source = $%d", argIndex)
		args = append(args, query.Source)
		argIndex++
	}

	// Add cursor pagination
	if query.Cursor != "" {
		// Decode cursor (simplified - in production you'd want proper cursor encoding)
		sql += fmt.Sprintf(" AND received_at < (SELECT received_at FROM events WHERE id = $%d)", argIndex)
		args = append(args, query.Cursor)
		argIndex++
	}

	// Order and limit
	sql += fmt.Sprintf(" ORDER BY received_at DESC LIMIT $%d", argIndex)
	args = append(args, query.Limit+1) // Fetch one extra to determine if there are more

	rows, err := s.db.Pool().Query(ctx, sql, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list events: %w", err)
	}
	defer rows.Close()

	var events []*types.Event
	for rows.Next() {
		var event types.Event
		err := rows.Scan(
			&event.ID, &event.TenantID, &event.Type, &event.Source,
			&event.Payload, &event.IdempotencyKey, &event.ReceivedAt,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("failed to scan event: %w", err)
		}
		events = append(events, &event)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("error iterating events: %w", err)
	}

	// Check if there are more results
	var nextCursor *string
	if len(events) > query.Limit {
		// Remove the extra event and set cursor to the last event's ID
		events = events[:query.Limit]
		lastEventID := events[len(events)-1].ID
		nextCursor = &lastEventID
	}

	return events, nextCursor, nil
}
