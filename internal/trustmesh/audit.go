package trustmesh

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

// AuditService manages audit logging and compliance reporting
type AuditService struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// NewAuditService creates a new audit service
func NewAuditService(db *pgxpool.Pool, logger *slog.Logger) *AuditService {
	return &AuditService{
		db:     db,
		logger: logger.With("component", "audit"),
	}
}

// LogEvent creates an audit log entry
func (as *AuditService) LogEvent(ctx context.Context, tenantID string, userID *string, eventType, resourceType, resourceID, action string, metadata map[string]string, ipAddress, userAgent, source, status string, errorMessage *string) error {
	entry := &AuditLogEntry{
		EntryID:      ulid.Make().String(),
		TenantID:     tenantID,
		UserID:       userID,
		EventType:    eventType,
		ResourceType: resourceType,
		ResourceID:   resourceID,
		Action:       action,
		Metadata:     metadata,
		IPAddress:    ipAddress,
		UserAgent:    userAgent,
		Source:       source,
		Status:       status,
		ErrorMessage: errorMessage,
		Timestamp:    time.Now(),
	}

	query := `
		INSERT INTO audit_log (
			entry_id, tenant_id, user_id, event_type, resource_type,
			resource_id, action, metadata_json, ip_address, user_agent,
			source, status, error_message, timestamp
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`

	_, err := as.db.Exec(ctx, query,
		entry.EntryID, entry.TenantID, entry.UserID, entry.EventType,
		entry.ResourceType, entry.ResourceID, entry.Action,
		entry.Metadata, entry.IPAddress, entry.UserAgent,
		entry.Source, entry.Status, entry.ErrorMessage, entry.Timestamp,
	)

	if err != nil {
		return errors.Wrap(err, "failed to create audit log entry")
	}

	// Update metrics
	AuditEvents.WithLabelValues(tenantID, eventType, resourceType, status).Inc()

	as.logger.Debug("audit event logged",
		"entry_id", entry.EntryID,
		"tenant_id", tenantID,
		"event_type", eventType,
		"action", action,
		"status", status)

	return nil
}

// LogDeliveryEvent logs a delivery-related audit event
func (as *AuditService) LogDeliveryEvent(ctx context.Context, tenantID, deliveryID, endpointID, action, status string, metadata map[string]string) error {
	return as.LogEvent(ctx, tenantID, nil, "delivery", "delivery", deliveryID, action, 
		map[string]string{
			"endpoint_id": endpointID,
			"metadata":    "", // Serialize metadata if needed
		}, "", "", "relayx-delivery", status, nil)
}

// LogPolicyEvent logs a policy-related audit event
func (as *AuditService) LogPolicyEvent(ctx context.Context, tenantID, userID, policyID, policyType, action, status string) error {
	return as.LogEvent(ctx, tenantID, &userID, "policy", policyType, policyID, action,
		map[string]string{
			"policy_type": policyType,
		}, "", "", "relayx-api", status, nil)
}

// LogComplianceEvent logs a compliance-related audit event
func (as *AuditService) LogComplianceEvent(ctx context.Context, tenantID, resourceID, complianceType, action, status string, metadata map[string]string) error {
	return as.LogEvent(ctx, tenantID, nil, "compliance", complianceType, resourceID, action,
		metadata, "", "", "relayx-trustmesh", status, nil)
}

// GetAuditLogs retrieves audit logs with filtering
func (as *AuditService) GetAuditLogs(ctx context.Context, tenantID string, filters AuditLogFilters) ([]*AuditLogEntry, error) {
	query := `
		SELECT entry_id, tenant_id, user_id, event_type, resource_type,
		       resource_id, action, metadata_json, ip_address, user_agent,
		       source, status, error_message, timestamp
		FROM audit_log
		WHERE tenant_id = $1`

	args := []interface{}{tenantID}
	argIndex := 2

	// Add filters
	if filters.EventType != "" {
		query += " AND event_type = $" + string(rune(argIndex))
		args = append(args, filters.EventType)
		argIndex++
	}

	if filters.ResourceType != "" {
		query += " AND resource_type = $" + string(rune(argIndex))
		args = append(args, filters.ResourceType)
		argIndex++
	}

	if filters.UserID != "" {
		query += " AND user_id = $" + string(rune(argIndex))
		args = append(args, filters.UserID)
		argIndex++
	}

	if !filters.StartTime.IsZero() {
		query += " AND timestamp >= $" + string(rune(argIndex))
		args = append(args, filters.StartTime)
		argIndex++
	}

	if !filters.EndTime.IsZero() {
		query += " AND timestamp <= $" + string(rune(argIndex))
		args = append(args, filters.EndTime)
		argIndex++
	}

	query += " ORDER BY timestamp DESC"

	if filters.Limit > 0 {
		query += " LIMIT $" + string(rune(argIndex))
		args = append(args, filters.Limit)
		argIndex++
	}

	if filters.Offset > 0 {
		query += " OFFSET $" + string(rune(argIndex))
		args = append(args, filters.Offset)
	}

	rows, err := as.db.Query(ctx, query, args...)
	if err != nil {
		return nil, errors.Wrap(err, "failed to query audit logs")
	}
	defer rows.Close()

	var logs []*AuditLogEntry
	for rows.Next() {
		var log AuditLogEntry

		err := rows.Scan(
			&log.EntryID, &log.TenantID, &log.UserID,
			&log.EventType, &log.ResourceType, &log.ResourceID,
			&log.Action, &log.Metadata, &log.IPAddress,
			&log.UserAgent, &log.Source, &log.Status,
			&log.ErrorMessage, &log.Timestamp,
		)

		if err != nil {
			return nil, errors.Wrap(err, "failed to scan audit log")
		}

		logs = append(logs, &log)
	}

	return logs, nil
}

// GenerateComplianceReport generates a compliance report for a tenant
func (as *AuditService) GenerateComplianceReport(ctx context.Context, tenantID string, startTime, endTime time.Time) (*ComplianceReport, error) {
	report := &ComplianceReport{
		TenantID:    tenantID,
		StartTime:   startTime,
		EndTime:     endTime,
		GeneratedAt: time.Now(),
	}

	// Get total events count
	totalQuery := `
		SELECT COUNT(*)
		FROM audit_log
		WHERE tenant_id = $1
		  AND timestamp BETWEEN $2 AND $3`

	err := as.db.QueryRow(ctx, totalQuery, tenantID, startTime, endTime).Scan(&report.TotalEvents)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get total events count")
	}

	// Get events by type
	typeQuery := `
		SELECT event_type, COUNT(*)
		FROM audit_log
		WHERE tenant_id = $1
		  AND timestamp BETWEEN $2 AND $3
		GROUP BY event_type`

	typeRows, err := as.db.Query(ctx, typeQuery, tenantID, startTime, endTime)
	if err != nil {
		return nil, errors.Wrap(err, "failed to query events by type")
	}
	defer typeRows.Close()

	report.EventsByType = make(map[string]int64)
	for typeRows.Next() {
		var eventType string
		var count int64
		if err := typeRows.Scan(&eventType, &count); err != nil {
			return nil, errors.Wrap(err, "failed to scan event type")
		}
		report.EventsByType[eventType] = count
	}

	// Get policy violations (from quarantine)
	violationQuery := `
		SELECT COUNT(*)
		FROM quarantined_deliveries
		WHERE tenant_id = $1
		  AND created_at BETWEEN $2 AND $3`

	err = as.db.QueryRow(ctx, violationQuery, tenantID, startTime, endTime).Scan(&report.PolicyViolations)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get policy violations count")
	}

	// Get sealed receipts count
	receiptQuery := `
		SELECT COUNT(*)
		FROM pod_receipts
		WHERE tenant_id = $1
		  AND sealed_at BETWEEN $2 AND $3`

	err = as.db.QueryRow(ctx, receiptQuery, tenantID, startTime, endTime).Scan(&report.SealedReceipts)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get sealed receipts count")
	}

	as.logger.Info("generated compliance report",
		"tenant_id", tenantID,
		"start_time", startTime,
		"end_time", endTime,
		"total_events", report.TotalEvents)

	return report, nil
}

// AuditLogFilters represents filters for audit log queries
type AuditLogFilters struct {
	EventType    string    `json:"event_type"`
	ResourceType string    `json:"resource_type"`
	UserID       string    `json:"user_id"`
	StartTime    time.Time `json:"start_time"`
	EndTime      time.Time `json:"end_time"`
	Limit        int       `json:"limit"`
	Offset       int       `json:"offset"`
}

// ComplianceReport represents a compliance report
type ComplianceReport struct {
	TenantID         string            `json:"tenant_id"`
	StartTime        time.Time         `json:"start_time"`
	EndTime          time.Time         `json:"end_time"`
	GeneratedAt      time.Time         `json:"generated_at"`
	TotalEvents      int64             `json:"total_events"`
	EventsByType     map[string]int64  `json:"events_by_type"`
	PolicyViolations int64             `json:"policy_violations"`
	SealedReceipts   int64             `json:"sealed_receipts"`
	ComplianceScore  float64           `json:"compliance_score"` // Calculated based on various factors
}