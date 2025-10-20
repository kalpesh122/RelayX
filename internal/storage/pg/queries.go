package pg

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Common query helpers to reduce boilerplate

type Querier interface {
	Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row
	Exec(ctx context.Context, sql string, arguments ...interface{}) (pgconn.CommandTag, error)
}

// QueryHelper provides common query patterns
type QueryHelper struct {
	db Querier
}

func NewQueryHelper(db Querier) *QueryHelper {
	return &QueryHelper{db: db}
}

// Exists checks if a record exists with given condition
func (q *QueryHelper) Exists(ctx context.Context, table string, condition string, args ...interface{}) (bool, error) {
	query := fmt.Sprintf("SELECT EXISTS(SELECT 1 FROM %s WHERE %s)", table, condition)
	var exists bool
	err := q.db.QueryRow(ctx, query, args...).Scan(&exists)
	return exists, err
}

// Count returns the count of records matching condition
func (q *QueryHelper) Count(ctx context.Context, table string, condition string, args ...interface{}) (int64, error) {
	query := fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE %s", table, condition)
	var count int64
	err := q.db.QueryRow(ctx, query, args...).Scan(&count)
	return count, err
}

// FindByID finds a single record by ID
func (q *QueryHelper) FindByID(ctx context.Context, table string, id string, dest ...interface{}) error {
	query := fmt.Sprintf("SELECT * FROM %s WHERE id = $1", table)
	return q.db.QueryRow(ctx, query, id).Scan(dest...)
}

// Pagination represents pagination parameters
type Pagination struct {
	Limit  int
	Cursor string
	Before bool // true for backwards pagination
}

// BuildPaginationQuery builds a pagination query with cursor
func BuildPaginationQuery(baseQuery string, orderBy string, pagination Pagination) (string, []interface{}) {
	args := make([]interface{}, 0, 2)

	query := baseQuery
	if pagination.Cursor != "" {
		if pagination.Before {
			query += fmt.Sprintf(" AND %s < $%d", orderBy, len(args)+1)
		} else {
			query += fmt.Sprintf(" AND %s > $%d", orderBy, len(args)+1)
		}
		args = append(args, pagination.Cursor)
	}

	query += fmt.Sprintf(" ORDER BY %s", orderBy)
	if pagination.Before {
		query += " DESC"
	}

	query += fmt.Sprintf(" LIMIT $%d", len(args)+1)
	args = append(args, pagination.Limit)

	return query, args
}

// Batch operations
type BatchOperation struct {
	Query string
	Args  []interface{}
}

// ExecuteBatch executes multiple operations in a single batch
func (q *QueryHelper) ExecuteBatch(ctx context.Context, operations []BatchOperation) error {
	if pool, ok := q.db.(*pgxpool.Pool); ok {
		batch := &pgx.Batch{}
		for _, op := range operations {
			batch.Queue(op.Query, op.Args...)
		}

		results := pool.SendBatch(ctx, batch)
		defer results.Close()

		for range operations {
			if _, err := results.Exec(); err != nil {
				return fmt.Errorf("batch operation failed: %w", err)
			}
		}
		return nil
	}

	// Fallback for non-pool queriers (like transactions)
	for _, op := range operations {
		if _, err := q.db.Exec(ctx, op.Query, op.Args...); err != nil {
			return fmt.Errorf("batch operation failed: %w", err)
		}
	}
	return nil
}

// TimeRange represents a time range for queries
type TimeRange struct {
	Start time.Time
	End   time.Time
}

// Common query constants
const (
	// Events table queries
	InsertEventQuery = `
		INSERT INTO events (id, tenant_id, type, source, payload, payload_hash, idempotency_key, received_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`

	FindEventQuery = `
		SELECT id, tenant_id, type, source, payload, payload_hash, idempotency_key, received_at
		FROM events WHERE id = $1 AND tenant_id = $2`

	FindEventByIdempotencyQuery = `
		SELECT id, payload_hash FROM events 
		WHERE tenant_id = $1 AND idempotency_key = $2 
		AND received_at >= $3 
		ORDER BY received_at DESC LIMIT 1`

	ListEventsQuery = `
		SELECT id, tenant_id, type, source, payload, received_at
		FROM events 
		WHERE tenant_id = $1 AND received_at >= $2 AND received_at <= $3
		ORDER BY received_at DESC`

	// Scheduler tasks queries
	InsertSchedulerTaskQuery = `
		INSERT INTO scheduler_tasks (tenant_id, kind, event_id, subscription_id, endpoint_id, attempt_no, priority, due_at, payload)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`

	LeaseTasksQuery = `
		WITH cte AS (
			SELECT id FROM scheduler_tasks 
			WHERE status = 'ready' AND due_at <= $1
			ORDER BY due_at ASC, priority DESC
			LIMIT $2 FOR UPDATE SKIP LOCKED
		)
		UPDATE scheduler_tasks t SET 
			status = 'leased', 
			leased_by = $3, 
			lease_expires_at = $4
		FROM cte WHERE t.id = cte.id
		RETURNING t.id, t.tenant_id, t.kind, t.event_id, t.subscription_id, t.endpoint_id, t.attempt_no, t.payload`

	MarkTaskDoneQuery = `
		UPDATE scheduler_tasks SET status = 'done' WHERE id = $1`

	// Subscriptions queries
	FindActiveSubscriptionsQuery = `
		SELECT id, tenant_id, sink_type, endpoint_id, queue_cfg, topic, filter, transform, shard_key_path
		FROM subscriptions 
		WHERE tenant_id = $1 AND status = 'active'`

	// Delivery attempts queries
	InsertDeliveryAttemptQuery = `
		INSERT INTO delivery_attempts (event_id, tenant_id, subscription_id, endpoint_id, attempt_no, status, http_code, latency_ms, response_snippet, error_kind)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`

	FindDeliveryAttemptsQuery = `
		SELECT id, event_id, tenant_id, subscription_id, endpoint_id, attempt_no, status, http_code, latency_ms, response_snippet, error_kind, created_at
		FROM delivery_attempts 
		WHERE tenant_id = $1 AND created_at >= $2 AND created_at <= $3
		ORDER BY created_at DESC`

	// DLQ queries
	InsertDLQItemQuery = `
		INSERT INTO dlq_items (tenant_id, event_id, subscription_id, endpoint_id, last_attempt_id, reason, error_detail)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`

	FindDLQItemsQuery = `
		SELECT id, tenant_id, event_id, subscription_id, endpoint_id, last_attempt_id, reason, error_detail, created_at, replayed_at
		FROM dlq_items 
		WHERE tenant_id = $1 AND replayed_at IS NULL
		ORDER BY created_at DESC`

	MarkDLQItemReplayedQuery = `
		UPDATE dlq_items SET replayed_at = $1 WHERE id = $2`

	// API keys queries
	FindAPIKeyByPrefixQuery = `
		SELECT id, tenant_id, prefix, secret_hash, scopes, name, created_at, last_used_at
		FROM api_keys WHERE prefix = $1`

	UpdateAPIKeyLastUsedQuery = `
		UPDATE api_keys SET last_used_at = $1 WHERE id = $2`

	// Endpoints queries
	FindEndpointQuery = `
		SELECT id, tenant_id, url, auth_type, auth_config, timeout_s, concurrency, backoff, status, created_at
		FROM endpoints WHERE id = $1 AND tenant_id = $2`

	ListEndpointsQuery = `
		SELECT id, tenant_id, url, auth_type, auth_config, timeout_s, concurrency, backoff, status, created_at
		FROM endpoints WHERE tenant_id = $1 ORDER BY created_at DESC`

	// Secret versions queries
	FindActiveSecretsQuery = `
		SELECT id, version, secret_hash FROM secret_versions 
		WHERE tenant_id = $1 AND endpoint_id = $2 AND active = true
		ORDER BY version DESC`
)
