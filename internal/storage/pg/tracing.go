package pg

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.opentelemetry.io/otel/attribute"

	"github.com/relayx/internal/observability"
)

// TracedQuery executes a query with tracing
func (db *DB) TracedQuery(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	ctx, span := observability.TraceDBOperation(ctx, "query", extractTableName(sql), sql)
	defer span.End()

	start := time.Now()
	rows, err := db.pool.Query(ctx, sql, args...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrDBDuration.Int64(duration.Milliseconds()),
	)

	// Record metrics
	observability.RecordDatabaseQuery(ctx, "query", extractTableName(sql), duration, err == nil)

	if err != nil {
		observability.SetSpanError(ctx, err)
	}

	return rows, err
}

// TracedQueryRow executes a query row with tracing
func (db *DB) TracedQueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	ctx, span := observability.TraceDBOperation(ctx, "query_row", extractTableName(sql), sql)
	defer span.End()

	start := time.Now()
	row := db.pool.QueryRow(ctx, sql, args...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrDBDuration.Int64(duration.Milliseconds()),
	)

	// Record metrics (assume success for query row since errors are deferred)
	observability.RecordDatabaseQuery(ctx, "query_row", extractTableName(sql), duration, true)

	return row
}

// TracedExec executes a command with tracing
func (db *DB) TracedExec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	ctx, span := observability.TraceDBOperation(ctx, "exec", extractTableName(sql), sql)
	defer span.End()

	start := time.Now()
	tag, err := db.pool.Exec(ctx, sql, args...)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrDBDuration.Int64(duration.Milliseconds()),
		attribute.Int64("db.rows_affected", tag.RowsAffected()),
	)

	// Record metrics
	observability.RecordDatabaseQuery(ctx, "exec", extractTableName(sql), duration, err == nil)

	if err != nil {
		observability.SetSpanError(ctx, err)
	}

	return tag, err
}

// TracedBegin starts a transaction with tracing
func (db *DB) TracedBegin(ctx context.Context) (pgx.Tx, error) {
	ctx, span := observability.TraceDBOperation(ctx, "begin", "transaction", "BEGIN")
	defer span.End()

	start := time.Now()
	tx, err := db.pool.Begin(ctx)
	duration := time.Since(start)

	observability.SetSpanAttributes(ctx,
		observability.AttrDBDuration.Int64(duration.Milliseconds()),
	)

	if err != nil {
		observability.SetSpanError(ctx, err)
	}

	return tx, err
}

// Helper function to extract table name from SQL query
func extractTableName(sql string) string {
	// Simple table name extraction - could be made more sophisticated
	words := strings.Fields(strings.ToUpper(sql))
	if len(words) < 2 {
		return "unknown"
	}

	switch words[0] {
	case "SELECT":
		for i, word := range words {
			if word == "FROM" && i+1 < len(words) {
				return strings.ToLower(words[i+1])
			}
		}
	case "INSERT":
		if words[1] == "INTO" && len(words) > 2 {
			return strings.ToLower(words[2])
		}
	case "UPDATE":
		if len(words) > 1 {
			return strings.ToLower(words[1])
		}
	case "DELETE":
		for i, word := range words {
			if word == "FROM" && i+1 < len(words) {
				return strings.ToLower(words[i+1])
			}
		}
	}

	return "unknown"
}
