package erasure

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

var (
	tracer = otel.Tracer("trace/erasure")
	meter  = otel.Meter("trace/erasure")
)

// Campaign represents an erasure campaign
type Campaign struct {
	ID           string     `json:"id" db:"id"`
	TenantID     string     `json:"tenant_id" db:"tenant_id"`
	IdentityKind string     `json:"identity_kind" db:"identity_kind"`
	IdentityTok  []byte     `json:"-" db:"identity_tok"` // Never expose raw token
	Since        *time.Time `json:"since" db:"since"`
	Until        *time.Time `json:"until" db:"until"`
	Status       string     `json:"status" db:"status"`
	RequestedBy  string     `json:"requested_by" db:"requested_by"`
	CreatedAt    time.Time  `json:"created_at" db:"created_at"`
	CompletedAt  *time.Time `json:"completed_at" db:"completed_at"`
	Tasks        []*Task    `json:"tasks,omitempty"`
}

// Task represents an erasure task for a specific vendor
type Task struct {
	ID           int64                  `json:"id" db:"id"`
	CampaignID   string                 `json:"campaign_id" db:"campaign_id"`
	VendorID     string                 `json:"vendor_id" db:"vendor_id"`
	Status       string                 `json:"status" db:"status"`
	AttemptCount int                    `json:"attempt_count" db:"attempt_count"`
	LastError    *string                `json:"last_error" db:"last_error"`
	ReceiptRef   map[string]interface{} `json:"receipt_ref" db:"receipt_ref"`
	CreatedAt    time.Time              `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time              `json:"updated_at" db:"updated_at"`
}

// VendorEstimate represents estimated record count for a vendor
type VendorEstimate struct {
	VendorID      string `json:"vendor_id"`
	EstimateCount int64  `json:"estimate_count"`
}

// CampaignStatus constants
const (
	CampaignRunning   = "running"
	CampaignCompleted = "completed"
	CampaignCanceled  = "canceled"
	CampaignFailed    = "failed"
)

// TaskStatus constants
const (
	TaskPending    = "pending"
	TaskInflight   = "inflight"
	TaskCompleted  = "completed"
	TaskNotFound   = "not_found"
	TaskException  = "exception"
	TaskCanceled   = "canceled"
)

// Store interface for campaign persistence
type Store interface {
	ResolveVendors(ctx context.Context, tenantID string, identityToken []byte, since, until *time.Time) ([]string, error)
}

// Orchestrator manages erasure campaigns and tasks
type Orchestrator struct {
	db      *pgxpool.Pool
	store   Store
	
	// Metrics
	campaignCounter    metric.Int64Counter
	taskCounter        metric.Int64Counter
	campaignDuration   metric.Int64Histogram
	activeCampaigns    metric.Int64Gauge
}

// New creates a new erasure orchestrator
func New(db *pgxpool.Pool, store Store) (*Orchestrator, error) {
	campaignCounter, err := meter.Int64Counter(
		"trace_campaigns_total",
		metric.WithDescription("Total number of erasure campaigns"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create campaign counter")
	}

	taskCounter, err := meter.Int64Counter(
		"trace_erasure_tasks_total",
		metric.WithDescription("Total number of erasure tasks"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create task counter")
	}

	campaignDuration, err := meter.Int64Histogram(
		"trace_campaign_duration_ms",
		metric.WithDescription("Campaign duration in milliseconds"),
		metric.WithUnit("ms"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create campaign duration histogram")
	}

	activeCampaigns, err := meter.Int64Gauge(
		"trace_active_campaigns",
		metric.WithDescription("Current number of active campaigns"),
	)
	if err != nil {
		return nil, errors.Wrap(err, "failed to create active campaigns gauge")
	}

	return &Orchestrator{
		db:               db,
		store:            store,
		campaignCounter:  campaignCounter,
		taskCounter:      taskCounter,
		campaignDuration: campaignDuration,
		activeCampaigns:  activeCampaigns,
	}, nil
}

// StartCampaign creates a new erasure campaign
func (o *Orchestrator) StartCampaign(ctx context.Context, tenantID, identityKind string, identityTok []byte, since, until *time.Time, requestedBy string) (*Campaign, []*VendorEstimate, error) {
	ctx, span := tracer.Start(ctx, "start_campaign")
	defer span.End()

	span.SetAttributes(
		attribute.String("tenant_id", tenantID),
		attribute.String("identity_kind", identityKind),
	)

	// Resolve affected vendors
	vendors, err := o.store.ResolveVendors(ctx, tenantID, identityTok, since, until)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to resolve vendors")
	}

	if len(vendors) == 0 {
		return nil, nil, errors.New("no vendors found for identity")
	}

	// Create campaign
	campaignID := ulid.Make().String()
	campaign := &Campaign{
		ID:           campaignID,
		TenantID:     tenantID,
		IdentityKind: identityKind,
		IdentityTok:  identityTok,
		Since:        since,
		Until:        until,
		Status:       CampaignRunning,
		RequestedBy:  requestedBy,
		CreatedAt:    time.Now(),
	}

	// Insert campaign
	query := `
		INSERT INTO erasure_campaigns (id, tenant_id, identity_kind, identity_tok, since, until, status, requested_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING created_at`

	err = o.db.QueryRow(ctx, query,
		campaign.ID,
		campaign.TenantID,
		campaign.IdentityKind,
		campaign.IdentityTok,
		campaign.Since,
		campaign.Until,
		campaign.Status,
		campaign.RequestedBy,
	).Scan(&campaign.CreatedAt)

	if err != nil {
		span.RecordError(err)
		return nil, nil, errors.Wrap(err, "failed to create campaign")
	}

	// Create tasks for each vendor
	estimates := make([]*VendorEstimate, 0, len(vendors))
	for _, vendorID := range vendors {
		task := &Task{
			CampaignID: campaignID,
			VendorID:   vendorID,
			Status:     TaskPending,
		}

		taskID, err := o.createTask(ctx, task)
		if err != nil {
			span.RecordError(err)
			continue // Log but continue with other vendors
		}

		task.ID = taskID
		campaign.Tasks = append(campaign.Tasks, task)

		// For now, use a placeholder estimate
		// In production, this would query lineage data
		estimates = append(estimates, &VendorEstimate{
			VendorID:      vendorID,
			EstimateCount: 1, // Placeholder
		})
	}

	// Record metrics
	o.campaignCounter.Add(ctx, 1)
	o.taskCounter.Add(ctx, int64(len(campaign.Tasks)))

	span.SetAttributes(
		attribute.String("campaign_id", campaignID),
		attribute.Int("vendor_count", len(vendors)),
		attribute.Int("task_count", len(campaign.Tasks)),
	)

	return campaign, estimates, nil
}

// GetCampaign retrieves a campaign with its tasks
func (o *Orchestrator) GetCampaign(ctx context.Context, campaignID string) (*Campaign, error) {
	ctx, span := tracer.Start(ctx, "get_campaign")
	defer span.End()

	span.SetAttributes(attribute.String("campaign_id", campaignID))

	// Get campaign
	campaignQuery := `
		SELECT id, tenant_id, identity_kind, identity_tok, since, until, status, requested_by, created_at, completed_at
		FROM erasure_campaigns
		WHERE id = $1`

	var campaign Campaign
	err := o.db.QueryRow(ctx, campaignQuery, campaignID).Scan(
		&campaign.ID,
		&campaign.TenantID,
		&campaign.IdentityKind,
		&campaign.IdentityTok,
		&campaign.Since,
		&campaign.Until,
		&campaign.Status,
		&campaign.RequestedBy,
		&campaign.CreatedAt,
		&campaign.CompletedAt,
	)

	if err != nil {
		span.RecordError(err)
		return nil, errors.Wrap(err, "failed to get campaign")
	}

	// Get tasks
	tasksQuery := `
		SELECT id, campaign_id, vendor_id, status, attempt_count, last_error, receipt_ref, created_at, updated_at
		FROM erasure_tasks
		WHERE campaign_id = $1
		ORDER BY created_at ASC`

	rows, err := o.db.Query(ctx, tasksQuery, campaignID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get campaign tasks")
	}
	defer rows.Close()

	for rows.Next() {
		var task Task
		var receiptRefJSON []byte

		err := rows.Scan(
			&task.ID,
			&task.CampaignID,
			&task.VendorID,
			&task.Status,
			&task.AttemptCount,
			&task.LastError,
			&receiptRefJSON,
			&task.CreatedAt,
			&task.UpdatedAt,
		)

		if err != nil {
			continue
		}

		// Unmarshal receipt reference
		if len(receiptRefJSON) > 0 {
			if err := json.Unmarshal(receiptRefJSON, &task.ReceiptRef); err != nil {
				// Continue with empty receipt ref
				task.ReceiptRef = make(map[string]interface{})
			}
		} else {
			task.ReceiptRef = make(map[string]interface{})
		}

		campaign.Tasks = append(campaign.Tasks, &task)
	}

	span.SetAttributes(attribute.Int("task_count", len(campaign.Tasks)))

	return &campaign, nil
}

// CancelCampaign cancels a running campaign
func (o *Orchestrator) CancelCampaign(ctx context.Context, campaignID string) error {
	ctx, span := tracer.Start(ctx, "cancel_campaign")
	defer span.End()

	span.SetAttributes(attribute.String("campaign_id", campaignID))

	tx, err := o.db.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to begin transaction")
	}
	defer tx.Rollback(ctx)

	// Update campaign status
	_, err = tx.Exec(ctx,
		"UPDATE erasure_campaigns SET status = $1, completed_at = NOW() WHERE id = $2 AND status = $3",
		CampaignCanceled, campaignID, CampaignRunning,
	)
	if err != nil {
		return errors.Wrap(err, "failed to cancel campaign")
	}

	// Cancel pending tasks
	_, err = tx.Exec(ctx,
		"UPDATE erasure_tasks SET status = $1, updated_at = NOW() WHERE campaign_id = $2 AND status IN ($3, $4)",
		TaskCanceled, campaignID, TaskPending, TaskInflight,
	)
	if err != nil {
		return errors.Wrap(err, "failed to cancel tasks")
	}

	if err := tx.Commit(ctx); err != nil {
		return errors.Wrap(err, "failed to commit cancellation")
	}

	return nil
}

// GetNextPendingTask retrieves the next pending task for processing
func (o *Orchestrator) GetNextPendingTask(ctx context.Context) (*Task, error) {
	ctx, span := tracer.Start(ctx, "get_next_pending_task")
	defer span.End()

	query := `
		UPDATE erasure_tasks 
		SET status = $1, updated_at = NOW()
		WHERE id = (
			SELECT id FROM erasure_tasks 
			WHERE status = $2 
			ORDER BY created_at ASC 
			LIMIT 1 
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, campaign_id, vendor_id, status, attempt_count, last_error, receipt_ref, created_at, updated_at`

	var task Task
	var receiptRefJSON []byte

	err := o.db.QueryRow(ctx, query, TaskInflight, TaskPending).Scan(
		&task.ID,
		&task.CampaignID,
		&task.VendorID,
		&task.Status,
		&task.AttemptCount,
		&receiptRefJSON,
		&task.CreatedAt,
		&task.UpdatedAt,
	)

	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil // No tasks available
		}
		return nil, errors.Wrap(err, "failed to get pending task")
	}

	// Unmarshal receipt reference
	if len(receiptRefJSON) > 0 {
		if err := json.Unmarshal(receiptRefJSON, &task.ReceiptRef); err != nil {
			task.ReceiptRef = make(map[string]interface{})
		}
	} else {
		task.ReceiptRef = make(map[string]interface{})
	}

	span.SetAttributes(
		attribute.Int64("task_id", task.ID),
		attribute.String("vendor_id", task.VendorID),
	)

	return &task, nil
}

// UpdateTaskStatus updates a task's status and metadata
func (o *Orchestrator) UpdateTaskStatus(ctx context.Context, taskID int64, status string, receiptRef map[string]interface{}, errorMessage *string) error {
	ctx, span := tracer.Start(ctx, "update_task_status")
	defer span.End()

	span.SetAttributes(
		attribute.Int64("task_id", taskID),
		attribute.String("status", status),
	)

	receiptJSON, err := json.Marshal(receiptRef)
	if err != nil {
		return errors.Wrap(err, "failed to marshal receipt reference")
	}

	query := `
		UPDATE erasure_tasks 
		SET status = $1, receipt_ref = $2, last_error = $3, attempt_count = attempt_count + 1, updated_at = NOW()
		WHERE id = $4`

	_, err = o.db.Exec(ctx, query, status, receiptJSON, errorMessage, taskID)
	if err != nil {
		span.RecordError(err)
		return errors.Wrap(err, "failed to update task status")
	}

	// Check if campaign should be completed
	if status == TaskCompleted || status == TaskNotFound || status == TaskException {
		if err := o.checkCampaignCompletion(ctx, taskID); err != nil {
			span.RecordError(err)
			// Non-fatal - campaign will be completed in next check
		}
	}

	return nil
}

// createTask creates a new erasure task
func (o *Orchestrator) createTask(ctx context.Context, task *Task) (int64, error) {
	query := `
		INSERT INTO erasure_tasks (campaign_id, vendor_id, status)
		VALUES ($1, $2, $3)
		RETURNING id, created_at, updated_at`

	var taskID int64
	err := o.db.QueryRow(ctx, query, task.CampaignID, task.VendorID, task.Status).Scan(
		&taskID,
		&task.CreatedAt,
		&task.UpdatedAt,
	)

	if err != nil {
		return 0, errors.Wrap(err, "failed to create task")
	}

	return taskID, nil
}

// checkCampaignCompletion checks if a campaign should be marked as completed
func (o *Orchestrator) checkCampaignCompletion(ctx context.Context, taskID int64) error {
	// Get campaign ID
	var campaignID string
	err := o.db.QueryRow(ctx, "SELECT campaign_id FROM erasure_tasks WHERE id = $1", taskID).Scan(&campaignID)
	if err != nil {
		return errors.Wrap(err, "failed to get campaign ID")
	}

	// Check if all tasks are in terminal status
	query := `
		SELECT COUNT(*) FROM erasure_tasks 
		WHERE campaign_id = $1 AND status NOT IN ($2, $3, $4, $5)`

	var pendingCount int
	err = o.db.QueryRow(ctx, query, campaignID, TaskCompleted, TaskNotFound, TaskException, TaskCanceled).Scan(&pendingCount)
	if err != nil {
		return errors.Wrap(err, "failed to count pending tasks")
	}

	// If no pending tasks, mark campaign as completed
	if pendingCount == 0 {
		_, err = o.db.Exec(ctx,
			"UPDATE erasure_campaigns SET status = $1, completed_at = NOW() WHERE id = $2 AND status = $3",
			CampaignCompleted, campaignID, CampaignRunning,
		)
		if err != nil {
			return errors.Wrap(err, "failed to complete campaign")
		}
	}

	return nil
}

// GetActiveCampaignCount returns the number of active campaigns
func (o *Orchestrator) GetActiveCampaignCount(ctx context.Context) (int64, error) {
	var count int64
	err := o.db.QueryRow(ctx, "SELECT COUNT(*) FROM erasure_campaigns WHERE status = $1", CampaignRunning).Scan(&count)
	if err != nil {
		return 0, errors.Wrap(err, "failed to get active campaign count")
	}

	o.activeCampaigns.Record(ctx, count)
	return count, nil
}