package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/relayx/internal/observability"
	"github.com/relayx/internal/storage/pg"
	"github.com/relayx/pkg/filters"
	"github.com/relayx/pkg/transforms"
	"github.com/relayx/pkg/types"
)

// Seeder handles delivery seeding - resolving subscriptions and creating delivery tasks
type Seeder struct {
	db              *pg.DB
	filterEngine    *filters.Engine
	transformEngine *transforms.Engine
}

// NewSeeder creates a new delivery seeder
func NewSeeder(db *pg.DB) *Seeder {
	return &Seeder{
		db:              db,
		filterEngine:    filters.NewEngine(),
		transformEngine: transforms.NewEngine(),
	}
}

// SeedDeliveryTasks creates delivery tasks for an event by resolving subscriptions and filters
func (s *Seeder) SeedDeliveryTasks(ctx context.Context, event *types.Event) ([]*DeliveryTask, error) {
	logger := observability.GetLogger(ctx)

	logger.Info("Seeding delivery tasks for event",
		"event_id", event.ID,
		"tenant_id", event.TenantID,
		"event_type", event.Type,
	)

	// Begin transaction for atomicity
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Find all active subscriptions for this tenant
	subscriptions, err := s.findMatchingSubscriptions(ctx, tx, event)
	if err != nil {
		return nil, fmt.Errorf("failed to find matching subscriptions: %w", err)
	}

	if len(subscriptions) == 0 {
		logger.Debug("No matching subscriptions found for event",
			"event_id", event.ID,
			"event_type", event.Type,
		)
		return nil, nil
	}

	logger.Info("Found matching subscriptions",
		"event_id", event.ID,
		"subscription_count", len(subscriptions),
	)

	// Create delivery tasks for matching subscriptions
	tasks := make([]*DeliveryTask, 0, len(subscriptions))
	now := time.Now()

	for _, sub := range subscriptions {
		// Skip if subscription doesn't match the event
		if !s.eventMatchesSubscription(ctx, event, sub) {
			logger.Debug("Subscription filters did not match event",
				"subscription_id", sub.ID,
				"event_id", event.ID,
			)
			continue
		}

		// Create delivery task
		taskID := types.NewDeliveryTaskID()
		task := &DeliveryTask{
			ID:             taskID,
			TenantID:       event.TenantID,
			EventID:        event.ID,
			SubscriptionID: sub.ID,
			EndpointID:     *sub.EndpointID, // We only handle webhook subscriptions for now
			Attempt:        0,
			Status:         "pending",
			ScheduledFor:   now, // Immediate delivery
			CreatedAt:      now,
			UpdatedAt:      now,
		}

		// Insert task into database
		insertQuery := `
			INSERT INTO delivery_tasks (
				id, tenant_id, event_id, subscription_id, endpoint_id,
				attempt, status, scheduled_for, created_at, updated_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		`

		_, err = tx.Exec(ctx, insertQuery,
			task.ID, task.TenantID, task.EventID, task.SubscriptionID, task.EndpointID,
			task.Attempt, task.Status, task.ScheduledFor, task.CreatedAt, task.UpdatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to insert delivery task: %w", err)
		}

		tasks = append(tasks, task)

		logger.Debug("Created delivery task",
			"task_id", task.ID,
			"subscription_id", sub.ID,
			"endpoint_id", task.EndpointID,
		)
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit delivery tasks: %w", err)
	}

	logger.Info("Successfully seeded delivery tasks",
		"event_id", event.ID,
		"task_count", len(tasks),
	)

	return tasks, nil
}

// findMatchingSubscriptions finds all active webhook subscriptions for the tenant
func (s *Seeder) findMatchingSubscriptions(ctx context.Context, tx pg.Tx, event *types.Event) ([]*types.Subscription, error) {
	// Query active webhook subscriptions with their endpoints
	query := `
		SELECT s.id, s.tenant_id, s.sink_type, s.endpoint_id, s.queue_cfg, s.topic,
		       s.event_types, s.filters, s.transform, s.shard_key_path, s.status, s.created_at,
		       e.id, e.tenant_id, e.url, e.auth_type, e.auth_config, e.timeout_s, 
		       e.concurrency, e.backoff, e.status, e.created_at
		FROM subscriptions s
		JOIN endpoints e ON s.endpoint_id = e.id
		WHERE s.tenant_id = $1 
		  AND s.status = 'active' 
		  AND s.sink_type = 'webhook'
		  AND e.status = 'active'
		  AND NOT EXISTS (
		      SELECT 1 FROM circuit_breaker_state cb 
		      WHERE cb.endpoint_id = e.id AND cb.state = 'open'
		  )
		ORDER BY s.created_at ASC
	`

	rows, err := tx.Query(ctx, query, event.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to query subscriptions: %w", err)
	}
	defer rows.Close()

	var subscriptions []*types.Subscription

	for rows.Next() {
		sub := &types.Subscription{}
		endpoint := &types.Endpoint{}

		err := rows.Scan(
			// Subscription fields
			&sub.ID, &sub.TenantID, &sub.SinkType, &sub.EndpointID, &sub.QueueCfg, &sub.Topic,
			&sub.EventTypes, &sub.Filters, &sub.Transform, &sub.ShardKeyPath, &sub.Status, &sub.CreatedAt,
			// Endpoint fields
			&endpoint.ID, &endpoint.TenantID, &endpoint.URL, &endpoint.AuthType, &endpoint.AuthConfig,
			&endpoint.TimeoutS, &endpoint.Concurrency, &endpoint.Backoff, &endpoint.Status, &endpoint.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan subscription: %w", err)
		}

		// Check if event type matches subscription
		if s.eventTypeMatches(event.Type, sub.EventTypes) {
			subscriptions = append(subscriptions, sub)
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating subscriptions: %w", err)
	}

	return subscriptions, nil
}

// eventTypeMatches checks if an event type matches subscription event types
func (s *Seeder) eventTypeMatches(eventType string, subscriptionTypes []string) bool {
	if len(subscriptionTypes) == 0 {
		return true // Empty means match all
	}

	for _, subType := range subscriptionTypes {
		if subType == "*" || subType == eventType {
			return true
		}

		// Support prefix matching (e.g., "user.*" matches "user.created")
		if len(subType) > 0 && subType[len(subType)-1] == '*' {
			prefix := subType[:len(subType)-1]
			if len(eventType) >= len(prefix) && eventType[:len(prefix)] == prefix {
				return true
			}
		}
	}

	return false
}

// eventMatchesSubscription checks if an event matches a subscription's filters
func (s *Seeder) eventMatchesSubscription(ctx context.Context, event *types.Event, subscription *types.Subscription) bool {
	logger := observability.GetLogger(ctx)

	// If no filters defined, the event matches
	if subscription.Filters == nil || len(subscription.Filters) == 0 {
		return true
	}

	// Parse filters
	var filterSpecs []types.FilterSpec
	if err := json.Unmarshal(subscription.Filters, &filterSpecs); err != nil {
		logger.Error("Failed to parse subscription filters",
			"subscription_id", subscription.ID,
			"error", err,
		)
		return false // Invalid filters reject the event
	}

	// Apply filters - all filters must match (AND logic)
	for i, filterSpec := range filterSpecs {
		matches, err := s.filterEngine.Evaluate(event, &filterSpec)
		if err != nil {
			logger.Error("Filter evaluation failed",
				"subscription_id", subscription.ID,
				"filter_index", i,
				"error", err,
			)
			return false // Filter errors reject the event
		}

		if !matches {
			logger.Debug("Event did not match filter",
				"subscription_id", subscription.ID,
				"filter_index", i,
				"event_id", event.ID,
			)
			return false
		}
	}

	logger.Debug("Event matched all subscription filters",
		"subscription_id", subscription.ID,
		"event_id", event.ID,
		"filter_count", len(filterSpecs),
	)

	return true
}

// createEventData creates a map representation of the event for filter evaluation
func (s *Seeder) createEventData(event *types.Event) map[string]interface{} {
	eventData := map[string]interface{}{
		"id":          event.ID,
		"tenant_id":   event.TenantID,
		"type":        event.Type,
		"source":      event.Source,
		"received_at": event.ReceivedAt.Format(time.RFC3339),
	}

	// Parse payload into event data if it's valid JSON
	if len(event.Payload) > 0 {
		var payload map[string]interface{}
		if err := json.Unmarshal(event.Payload, &payload); err == nil {
			eventData["data"] = payload
		} else {
			// If payload is not valid JSON, include it as a string
			eventData["data"] = string(event.Payload)
		}
	}

	// Add metadata
	eventData["metadata"] = map[string]interface{}{
		"idempotency_key": event.IdempotencyKey,
		"received_at":     event.ReceivedAt.Unix(),
	}

	return eventData
}

// TransformEventForDelivery applies subscription transforms to an event
func (s *Seeder) TransformEventForDelivery(ctx context.Context, event *types.Event, subscription *types.Subscription) (map[string]interface{}, error) {
	logger := observability.GetLogger(ctx)

	// Start with the base event data
	eventData := s.createEventData(event)

	// If no transform is specified, return the original data
	if subscription.Transform == nil || len(subscription.Transform) == 0 {
		return eventData, nil
	}

	// Parse transform specification
	var transformSpec types.TransformSpec
	if err := json.Unmarshal(subscription.Transform, &transformSpec); err != nil {
		return nil, fmt.Errorf("failed to parse transform spec: %w", err)
	}

	// Apply transformation using PreviewTransform to get the data map
	transformed, err := s.transformEngine.PreviewTransform(event, &transformSpec)
	if err != nil {
		logger.Error("Event transformation failed",
			"subscription_id", subscription.ID,
			"event_id", event.ID,
			"error", err,
		)
		return nil, fmt.Errorf("transformation failed: %w", err)
	}

	logger.Debug("Event transformed for delivery",
		"subscription_id", subscription.ID,
		"event_id", event.ID,
	)

	return transformed, nil
}

// SeedTasksForReplay creates delivery tasks for event replay
func (s *Seeder) SeedTasksForReplay(ctx context.Context, events []*types.Event, subscriptionIDs []string) ([]*DeliveryTask, error) {
	logger := observability.GetLogger(ctx)

	if len(events) == 0 {
		return nil, nil
	}

	logger.Info("Seeding delivery tasks for replay",
		"event_count", len(events),
		"subscription_count", len(subscriptionIDs),
	)

	// Begin transaction
	tx, err := s.db.Pool().Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var allTasks []*DeliveryTask
	now := time.Now()

	for _, event := range events {
		// Get specified subscriptions for this tenant
		subscriptions, err := s.getSubscriptionsByIDs(ctx, tx, event.TenantID, subscriptionIDs)
		if err != nil {
			return nil, fmt.Errorf("failed to get subscriptions: %w", err)
		}

		// Create tasks for each matching subscription
		for _, sub := range subscriptions {
			if s.eventMatchesSubscription(ctx, event, sub) {
				taskID := types.NewDeliveryTaskID()
				task := &DeliveryTask{
					ID:             taskID,
					TenantID:       event.TenantID,
					EventID:        event.ID,
					SubscriptionID: sub.ID,
					EndpointID:     *sub.EndpointID,
					Attempt:        0,
					Status:         "pending",
					ScheduledFor:   now,
					CreatedAt:      now,
					UpdatedAt:      now,
				}

				// Insert replay task
				insertQuery := `
					INSERT INTO delivery_tasks (
						id, tenant_id, event_id, subscription_id, endpoint_id,
						attempt, status, scheduled_for, created_at, updated_at
					) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				`

				_, err = tx.Exec(ctx, insertQuery,
					task.ID, task.TenantID, task.EventID, task.SubscriptionID, task.EndpointID,
					task.Attempt, task.Status, task.ScheduledFor, task.CreatedAt, task.UpdatedAt,
				)
				if err != nil {
					return nil, fmt.Errorf("failed to insert replay task: %w", err)
				}

				allTasks = append(allTasks, task)
			}
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("failed to commit replay tasks: %w", err)
	}

	logger.Info("Successfully seeded replay tasks",
		"task_count", len(allTasks),
	)

	return allTasks, nil
}

// getSubscriptionsByIDs retrieves subscriptions by their IDs
func (s *Seeder) getSubscriptionsByIDs(ctx context.Context, tx pg.Tx, tenantID string, subscriptionIDs []string) ([]*types.Subscription, error) {
	if len(subscriptionIDs) == 0 {
		return nil, nil
	}

	query := `
		SELECT s.id, s.tenant_id, s.sink_type, s.endpoint_id, s.queue_cfg, s.topic,
		       s.event_types, s.filters, s.transform, s.shard_key_path, s.status, s.created_at
		FROM subscriptions s
		JOIN endpoints e ON s.endpoint_id = e.id
		WHERE s.tenant_id = $1 
		  AND s.id = ANY($2)
		  AND s.status = 'active' 
		  AND s.sink_type = 'webhook'
		  AND e.status = 'active'
	`

	rows, err := tx.Query(ctx, query, tenantID, subscriptionIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to query subscriptions by IDs: %w", err)
	}
	defer rows.Close()

	var subscriptions []*types.Subscription

	for rows.Next() {
		sub := &types.Subscription{}
		err := rows.Scan(
			&sub.ID, &sub.TenantID, &sub.SinkType, &sub.EndpointID, &sub.QueueCfg, &sub.Topic,
			&sub.EventTypes, &sub.Filters, &sub.Transform, &sub.ShardKeyPath, &sub.Status, &sub.CreatedAt,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan subscription: %w", err)
		}

		subscriptions = append(subscriptions, sub)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating subscriptions: %w", err)
	}

	return subscriptions, nil
}
