package trustmesh

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pkg/errors"
)

// QuarantineWorker handles quarantined delivery processing
type QuarantineWorker struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// RetentionWorker handles data retention cleanup
type RetentionWorker struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// ComplianceWorker handles compliance-related background tasks
type ComplianceWorker struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// NewQuarantineWorker creates a new quarantine worker
func NewQuarantineWorker(db *pgxpool.Pool, logger *slog.Logger) *QuarantineWorker {
	return &QuarantineWorker{
		db:     db,
		logger: logger.With("worker", "quarantine"),
	}
}

// NewRetentionWorker creates a new retention worker
func NewRetentionWorker(db *pgxpool.Pool, logger *slog.Logger) *RetentionWorker {
	return &RetentionWorker{
		db:     db,
		logger: logger.With("worker", "retention"),
	}
}

// NewComplianceWorker creates a new compliance worker
func NewComplianceWorker(db *pgxpool.Pool, logger *slog.Logger) *ComplianceWorker {
	return &ComplianceWorker{
		db:     db,
		logger: logger.With("worker", "compliance"),
	}
}

// QuarantineWorker methods

// Start starts the quarantine worker
func (qw *QuarantineWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	qw.logger.Info("starting quarantine worker")

	for {
		select {
		case <-ctx.Done():
			qw.logger.Info("quarantine worker stopping")
			return
		case <-ticker.C:
			if err := qw.processExpiredQuarantine(ctx); err != nil {
				qw.logger.Error("failed to process expired quarantine", "error", err)
			}
		}
	}
}

// processExpiredQuarantine handles expired quarantine items
func (qw *QuarantineWorker) processExpiredQuarantine(ctx context.Context) error {
	// Find expired quarantine items
	query := `
		UPDATE quarantined_deliveries
		SET status = 'expired'
		WHERE status = 'pending' 
		  AND expires_at < NOW()
		RETURNING delivery_id, tenant_id`

	rows, err := qw.db.Query(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to update expired quarantine")
	}
	defer rows.Close()

	expiredCount := 0
	for rows.Next() {
		var deliveryID, tenantID string
		if err := rows.Scan(&deliveryID, &tenantID); err != nil {
			qw.logger.Error("failed to scan expired item", "error", err)
			continue
		}

		expiredCount++
		qw.logger.Debug("expired quarantine item",
			"delivery_id", deliveryID,
			"tenant_id", tenantID)

		// Update metrics
		QuarantineReviews.WithLabelValues(tenantID, "expired").Inc()
	}

	if expiredCount > 0 {
		qw.logger.Info("processed expired quarantine items", "count", expiredCount)
	}

	return nil
}

// RetentionWorker methods

// Start starts the retention worker
func (rw *RetentionWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Hour) // Run hourly
	defer ticker.Stop()

	rw.logger.Info("starting retention worker")

	for {
		select {
		case <-ctx.Done():
			rw.logger.Info("retention worker stopping")
			return
		case <-ticker.C:
			if err := rw.cleanupExpiredData(ctx); err != nil {
				rw.logger.Error("failed to cleanup expired data", "error", err)
			}
		}
	}
}

// cleanupExpiredData removes data that has exceeded its retention period
func (rw *RetentionWorker) cleanupExpiredData(ctx context.Context) error {
	// Clean up expired PoD receipts
	if err := rw.cleanupExpiredReceipts(ctx); err != nil {
		return err
	}

	// Clean up expired quarantine items
	if err := rw.cleanupExpiredQuarantine(ctx); err != nil {
		return err
	}

	// Clean up old audit logs
	if err := rw.cleanupOldAuditLogs(ctx); err != nil {
		return err
	}

	return nil
}

func (rw *RetentionWorker) cleanupExpiredReceipts(ctx context.Context) error {
	query := `
		DELETE FROM pod_receipts
		WHERE retention_until IS NOT NULL
		  AND retention_until < NOW()
		  AND sealed_at IS NOT NULL` // Only delete sealed receipts

	result, err := rw.db.Exec(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to cleanup expired receipts")
	}

	deletedCount := result.RowsAffected()
	if deletedCount > 0 {
		rw.logger.Info("cleaned up expired PoD receipts", "count", deletedCount)
	}

	return nil
}

func (rw *RetentionWorker) cleanupExpiredQuarantine(ctx context.Context) error {
	// Delete quarantine items that expired more than 30 days ago
	query := `
		DELETE FROM quarantined_deliveries
		WHERE status IN ('expired', 'rejected')
		  AND expires_at < NOW() - INTERVAL '30 days'`

	result, err := rw.db.Exec(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to cleanup expired quarantine")
	}

	deletedCount := result.RowsAffected()
	if deletedCount > 0 {
		rw.logger.Info("cleaned up expired quarantine items", "count", deletedCount)
	}

	return nil
}

func (rw *RetentionWorker) cleanupOldAuditLogs(ctx context.Context) error {
	// Keep audit logs for 7 years (regulatory requirement)
	query := `
		DELETE FROM audit_log
		WHERE timestamp < NOW() - INTERVAL '7 years'`

	result, err := rw.db.Exec(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to cleanup old audit logs")
	}

	deletedCount := result.RowsAffected()
	if deletedCount > 0 {
		rw.logger.Info("cleaned up old audit logs", "count", deletedCount)
	}

	return nil
}

// ComplianceWorker methods

// Start starts the compliance worker
func (cw *ComplianceWorker) Start(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	cw.logger.Info("starting compliance worker")

	for {
		select {
		case <-ctx.Done():
			cw.logger.Info("compliance worker stopping")
			return
		case <-ticker.C:
			if err := cw.processComplianceTasks(ctx); err != nil {
				cw.logger.Error("failed to process compliance tasks", "error", err)
			}
		}
	}
}

// processComplianceTasks handles various compliance-related tasks
func (cw *ComplianceWorker) processComplianceTasks(ctx context.Context) error {
	// Check for BYOK key rotation
	if err := cw.checkKeyRotation(ctx); err != nil {
		cw.logger.Error("key rotation check failed", "error", err)
	}

	// Generate compliance reports
	if err := cw.generateComplianceMetrics(ctx); err != nil {
		cw.logger.Error("compliance metrics generation failed", "error", err)
	}

	return nil
}

func (cw *ComplianceWorker) checkKeyRotation(ctx context.Context) error {
	// Find keys that need rotation
	query := `
		SELECT key_id, tenant_id, name, rotation_days, created_at
		FROM byok_keys
		WHERE status = 'active'
		  AND rotation_days > 0
		  AND created_at + (rotation_days || ' days')::INTERVAL < NOW()`

	rows, err := cw.db.Query(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to query keys needing rotation")
	}
	defer rows.Close()

	for rows.Next() {
		var keyID, tenantID, name string
		var rotationDays int
		var createdAt time.Time

		if err := rows.Scan(&keyID, &tenantID, &name, &rotationDays, &createdAt); err != nil {
			cw.logger.Error("failed to scan key rotation data", "error", err)
			continue
		}

		cw.logger.Warn("key needs rotation",
			"key_id", keyID,
			"tenant_id", tenantID,
			"name", name,
			"days_since_creation", int(time.Since(createdAt).Hours()/24))

		// In production, this would trigger an automated rotation or alert
		// For now, just log the warning
	}

	return nil
}

func (cw *ComplianceWorker) generateComplianceMetrics(ctx context.Context) error {
	// Update pending quarantine gauge
	query := `
		SELECT tenant_id, COUNT(*)
		FROM quarantined_deliveries
		WHERE status = 'pending'
		GROUP BY tenant_id`

	rows, err := cw.db.Query(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to query pending quarantine")
	}
	defer rows.Close()

	for rows.Next() {
		var tenantID string
		var count int64

		if err := rows.Scan(&tenantID, &count); err != nil {
			cw.logger.Error("failed to scan quarantine metrics", "error", err)
			continue
		}

		PendingQuarantine.WithLabelValues(tenantID).Set(float64(count))
	}

	// Update pending receipts gauge
	query = `
		SELECT tenant_id, COUNT(*)
		FROM pod_receipts
		WHERE sealed_at IS NULL
		GROUP BY tenant_id`

	rows, err = cw.db.Query(ctx, query)
	if err != nil {
		return errors.Wrap(err, "failed to query pending receipts")
	}
	defer rows.Close()

	for rows.Next() {
		var tenantID string
		var count int64

		if err := rows.Scan(&tenantID, &count); err != nil {
			cw.logger.Error("failed to scan receipt metrics", "error", err)
			continue
		}

		PendingReceipts.WithLabelValues(tenantID).Set(float64(count))
	}

	return nil
}