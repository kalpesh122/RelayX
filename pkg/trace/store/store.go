package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/relayx/backend/pkg/trace/capture"
)

var (
	tracer = otel.Tracer("trace/store")
	meter  = otel.Meter("trace/store")
)

// Store provides database operations for TraceGraph lineage and erasure
type Store struct {
	db *pgxpool.Pool
	
	// Metrics
	insertCounter    metric.Int64Counter
	insertDuration   metric.Int64Histogram
	queryCounter     metric.Int64Counter
	queryDuration    metric.Int64Histogram
}

// VendorInfo represents vendor information for lineage queries
type VendorInfo struct {
	VendorID  string    `json:"vendor_id"`
	Name      string    `json:"name"`
	Count     int64     `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Paths     []string  `json:"paths"`
}

// FieldMapResult represents field mapping results
type FieldMapResult struct {
	Vendors       []VendorCount       `json:"vendors"`
	Subscriptions []SubscriptionCount `json:"subscriptions"`
}

// VendorCount represents vendor usage count
type VendorCount struct {
	VendorID string `json:"vendor_id"`
	Count    int64  `json:"count"`
}

// SubscriptionCount represents subscription usage count
type SubscriptionCount struct {
	SubscriptionID string `json:"subscription_id"`
	Count          int64  `json:"count"`
}

// New creates a new TraceGraph store
func New(db *pgxpool.Pool) (*Store, error) {
	insertCounter, err := meter.Int64Counter(
		"trace_store_inserts_total",
		metric.WithDescription("Total number of lineage inserts"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create insert counter")
	}

	insertDuration, err := meter.Int64Histogram(
		"trace_store_insert_duration_ms",
		metric.WithDescription("Lineage insert duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create insert duration histogram")
	}

	queryCounter, err := meter.Int64Counter(
		"trace_store_queries_total",
		metric.WithDescription("Total number of lineage queries"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create query counter")
	}

	queryDuration, err := meter.Int64Histogram(
		"trace_store_query_duration_ms",
		metric.WithDescription("Lineage query duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create query duration histogram")
	}

	return &Store{
		db:             db,
		insertCounter:  insertCounter,
		insertDuration: insertDuration,
		queryCounter:   queryCounter,
		queryDuration:  queryDuration,
	}, nil
}

// InsertLineage inserts a lineage record with field data
func (s *Store) InsertLineage(ctx context.Context, attempt capture.AttemptInfo, vendorID string, fields []capture.FieldItem) error {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "insert_lineage")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", attempt.TenantID),
		attribute.String("event_id", attempt.EventID),
		attribute.String("vendor_id", vendorID),
		attribute.Int("field_count", len(fields)),
	)

	// Convert fields to JSONB format
	fieldsJSON, err := capture.FieldsToJSON(fields)
	if err != nil {
		return errors.Wrap(err, "failed to convert fields to JSON")
	}

	// Convert receipt reference to JSONB
	var receiptJSON []byte
	if attempt.ReceiptRef != nil {
		receiptJSON, err = json.Marshal(attempt.ReceiptRef)
		if err != nil {
			return errors.Wrap(err, "failed to marshal receipt reference")
		}
	} else {
		receiptJSON = []byte("{}")
	}

	// Insert using the optimized stored procedure
	query := `SELECT insert_lineage_with_identity($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`
	
	var lineageID int64
	err = s.db.QueryRow(ctx, query,
		attempt.TenantID,
		attempt.ID,
		attempt.EventID,
		attempt.SubscriptionID,
		attempt.EndpointID,
		vendorID,
		attempt.EventType,
		attempt.DeliveredAt,
		attempt.BlockID,
		receiptJSON,
		fieldsJSON,
	).Scan(&lineageID)

	if err != nil {
		span.RecordError(err)
		return errors.Wrap(err, "failed to insert lineage record")
	}

	// Record metrics
	duration := time.Since(start)
	s.insertDuration.Record(ctx, duration.Milliseconds())
	s.insertCounter.Add(ctx, 1)

	span.SetAttributes(
		attribute.Int64("lineage_id", lineageID),
		attribute.Int64("duration_ms", duration.Milliseconds()),
	)

	return nil
}

// QueryByToken searches lineage records by identity token
func (s *Store) QueryByToken(ctx context.Context, tenantID, identityKind string, token []byte, since, until *time.Time) ([]VendorInfo, error) {
	start := time.Now()
	ctx, span := tracer.Start(ctx, "query_by_token")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("identity_kind", identityKind),
		attribute.Int("token_size", len(token)),
	)

	// Build time range conditions
	var timeCondition string
	var args []interface{}
	argIndex := 4

	args = []interface{}{tenantID, token, identityKind}

	if since != nil || until != nil {
		timeCondition = " AND le.delivered_at"
		if since != nil && until != nil {
			timeCondition += " BETWEEN $" + fmt.Sprintf("%d", argIndex) + " AND $" + fmt.Sprintf("%d", argIndex+1)
			args = append(args, *since, *until)
			argIndex += 2
		} else if since != nil {
			timeCondition += " >= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *since)
			argIndex++
		} else {
			timeCondition += " <= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *until)
			argIndex++
		}
	}

	query := `
		SELECT 
			le.vendor_id,
			vc.name,
			COUNT(*) as event_count,
			MIN(le.delivered_at) as first_seen,
			MAX(le.delivered_at) as last_seen,
			array_agg(DISTINCT lf.path) as paths
		FROM lineage_events le
		JOIN lineage_fields lf ON le.id = lf.lineage_id
		JOIN vendor_catalog vc ON le.vendor_id = vc.vendor_id
		WHERE le.tenant_id = $1 
		  AND lf.tok_16 = $2` + timeCondition + `
		GROUP BY le.vendor_id, vc.name
		ORDER BY event_count DESC, first_seen ASC`

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to query lineage by token")
	}
	defer rows.Close()

	var vendors []VendorInfo
	for rows.Next() {
		var vendor VendorInfo
		var paths []string
		
		err := rows.Scan(
			&vendor.VendorID,
			&vendor.Name,
			&vendor.Count,
			&vendor.FirstSeen,
			&vendor.LastSeen,
			&paths,
		)
		if err != nil {
			span.RecordError(err)
			return nil, errors.Wrap(err, "failed to scan vendor row")
		}

		vendor.Paths = paths
		vendors = append(vendors, vendor)
	}

	if err := rows.Err(); err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "error iterating vendor rows")
	}

	// Record metrics
	duration := time.Since(start)
	s.queryDuration.Record(ctx, duration.Milliseconds())
	s.queryCounter.Add(ctx, 1)

	span.SetAttributes(
		attribute.Int("result_count", len(vendors)),
		attribute.Int64("duration_ms", duration.Milliseconds()),
	)

	return vendors, nil
}

// ResolveVendors finds all vendors that have seen a given identity token
func (s *Store) ResolveVendors(ctx context.Context, tenantID string, identityToken []byte, since, until *time.Time) ([]string, error) {
	ctx, span := tracer.Start(ctx, "resolve_vendors")
	defer span.End()

	// Build time range conditions
	var timeCondition string
	var args []interface{}
	argIndex := 3

	args = []interface{}{tenantID, identityToken}

	if since != nil || until != nil {
		timeCondition = " AND le.delivered_at"
		if since != nil && until != nil {
			timeCondition += " BETWEEN $" + fmt.Sprintf("%d", argIndex) + " AND $" + fmt.Sprintf("%d", argIndex+1)
			args = append(args, *since, *until)
		} else if since != nil {
			timeCondition += " >= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *since)
		} else {
			timeCondition += " <= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *until)
		}
	}

	query := `
		SELECT DISTINCT le.vendor_id
		FROM lineage_events le
		JOIN lineage_fields lf ON le.id = lf.lineage_id
		WHERE le.tenant_id = $1 
		  AND lf.tok_16 = $2` + timeCondition

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to resolve vendors")
	}
	defer rows.Close()

	var vendors []string
	for rows.Next() {
		var vendorID string
		if err := rows.Scan(&vendorID); err != nil {
			return nil, errors.Wrap(err, "failed to scan vendor ID")
		}
		vendors = append(vendors, vendorID)
	}

	span.SetAttributes(attribute.Int("vendor_count", len(vendors)))

	return vendors, nil
}

// FieldMap returns field usage across vendors and subscriptions
func (s *Store) FieldMap(ctx context.Context, tenantID, path string, since, until *time.Time) (*FieldMapResult, error) {
	ctx, span := tracer.Start(ctx, "field_map")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("path", path),
	)

	// Build time range conditions
	var timeCondition string
	var args []interface{}
	argIndex := 3

	args = []interface{}{tenantID, path}

	if since != nil || until != nil {
		timeCondition = " AND le.delivered_at"
		if since != nil && until != nil {
			timeCondition += " BETWEEN $" + fmt.Sprintf("%d", argIndex) + " AND $" + fmt.Sprintf("%d", argIndex+1)
			args = append(args, *since, *until)
		} else if since != nil {
			timeCondition += " >= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *since)
		} else {
			timeCondition += " <= $" + fmt.Sprintf("%d", argIndex)
			args = append(args, *until)
		}
	}

	// Query vendors
	vendorQuery := `
		SELECT le.vendor_id, COUNT(*)
		FROM lineage_events le
		JOIN lineage_fields lf ON le.id = lf.lineage_id
		WHERE le.tenant_id = $1 
		  AND lf.path = $2` + timeCondition + `
		GROUP BY le.vendor_id
		ORDER BY COUNT(*) DESC`

	vendorRows, err := s.db.Query(ctx, vendorQuery, args...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to query vendor field map")
	}
	defer vendorRows.Close()

	var vendors []VendorCount
	for vendorRows.Next() {
		var vendor VendorCount
		if err := vendorRows.Scan(&vendor.VendorID, &vendor.Count); err != nil {
			return nil, errors.Wrap(err, "failed to scan vendor count")
		}
		vendors = append(vendors, vendor)
	}

	// Query subscriptions
	subQuery := `
		SELECT le.subscription_id, COUNT(*)
		FROM lineage_events le
		JOIN lineage_fields lf ON le.id = lf.lineage_id
		WHERE le.tenant_id = $1 
		  AND lf.path = $2` + timeCondition + `
		GROUP BY le.subscription_id
		ORDER BY COUNT(*) DESC`

	subRows, err := s.db.Query(ctx, subQuery, args...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to query subscription field map")
	}
	defer subRows.Close()

	var subscriptions []SubscriptionCount
	for subRows.Next() {
		var sub SubscriptionCount
		if err := subRows.Scan(&sub.SubscriptionID, &sub.Count); err != nil {
			return nil, errors.Wrap(err, "failed to scan subscription count")
		}
		subscriptions = append(subscriptions, sub)
	}

	span.SetAttributes(
		attribute.Int("vendor_count", len(vendors)),
		attribute.Int("subscription_count", len(subscriptions)),
	)

	return &FieldMapResult{
		Vendors:       vendors,
		Subscriptions: subscriptions,
	}, nil
}

// CleanupOldPartitions removes old lineage partitions based on retention policy
func (s *Store) CleanupOldPartitions(ctx context.Context, retentionDays int) error {
	ctx, span := tracer.Start(ctx, "cleanup_old_partitions")
	defer span.End()

	// Calculate cutoff date
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	cutoffMonth := cutoff.Format("2006_01")

	// Find partitions older than cutoff
	query := `
		SELECT schemaname, tablename 
		FROM pg_tables 
		WHERE schemaname = 'public' 
		  AND tablename LIKE 'lineage_events_%' 
		  AND tablename < 'lineage_events_' || $1`

	rows, err := s.db.Query(ctx, query, cutoffMonth)
	if err != nil {
		return errors.Wrap(err, "failed to find old partitions")
	}
	defer rows.Close()

	var droppedCount int
	for rows.Next() {
		var schemaName, tableName string
		if err := rows.Scan(&schemaName, &tableName); err != nil {
			continue
		}

		// Drop the partition
		dropQuery := fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", schemaName, tableName)
		if _, err := s.db.Exec(ctx, dropQuery); err != nil {
			span.RecordError(err)
			continue // Log but continue with other partitions
		}

		droppedCount++
	}

	span.SetAttributes(attribute.Int("dropped_partitions", droppedCount))

	return nil
}

// CreateMonthlyPartition creates a new monthly partition for lineage events
func (s *Store) CreateMonthlyPartition(ctx context.Context, year int, month time.Month) error {
	ctx, span := tracer.Start(ctx, "create_monthly_partition")
	defer span.End()

	tableName := fmt.Sprintf("lineage_events_%04d_%02d", year, month)
	startDate := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
	endDate := startDate.AddDate(0, 1, 0)

	query := fmt.Sprintf(`
		CREATE TABLE %s PARTITION OF lineage_events 
		FOR VALUES FROM ('%s') TO ('%s')`,
		tableName,
		startDate.Format("2006-01-02"),
		endDate.Format("2006-01-02"),
	)

	_, err := s.db.Exec(ctx, query)
	if err != nil {
		return errors.Wrapf(err, "failed to create partition %s", tableName)
	}

	span.SetAttributes(
		attribute.String("partition_name", tableName),
		attribute.String("start_date", startDate.Format("2006-01-02")),
		attribute.String("end_date", endDate.Format("2006-01-02")),
	)

	return nil
}

// RefreshMaterializedView refreshes the vendor field stats materialized view
func (s *Store) RefreshMaterializedView(ctx context.Context) error {
	ctx, span := tracer.Start(ctx, "refresh_materialized_view")
	defer span.End()

	_, err := s.db.Exec(ctx, "REFRESH MATERIALIZED VIEW CONCURRENTLY vendor_field_stats")
	if err != nil {
		return errors.Wrap(err, "failed to refresh materialized view")
	}

	return nil
}