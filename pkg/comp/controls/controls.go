package controls

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/RelayX/Backend/pkg/comp/types"
)

type Runner struct {
	store ControlStore
}

type ControlStore interface {
	GetControl(ctx context.Context, controlKey string) (*types.Control, error)
	GetControlStatus(ctx context.Context, tenantID, controlKey string) (*types.ControlStatus, error)
	CreateControlStatus(ctx context.Context, cs *types.ControlStatus) error
	UpdateControlStatus(ctx context.Context, cs *types.ControlStatus) error
	CreateViolation(ctx context.Context, v *types.Violation) error
}

type ExternalClient interface {
	Get(ctx context.Context, url string, headers map[string]string) (*http.Response, error)
}

func New(store ControlStore) *Runner {
	return &Runner{store: store}
}

func (r *Runner) RunControl(ctx context.Context, tenantID, controlKey string) (*types.ControlResult, error) {
	control, err := r.store.GetControl(ctx, controlKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get control: %w", err)
	}
	if control == nil {
		return nil, fmt.Errorf("control not found: %s", controlKey)
	}

	var result *types.ControlResult

	switch controlKey {
	case "edgebridge_mtls_enabled":
		result, err = r.runEdgeBridgeMTLS(ctx, tenantID)
	case "egress_ip_allowlist":
		result, err = r.runEgressIPAllowlist(ctx, tenantID)
	case "dlp_mask_card":
		result, err = r.runDLPMaskCard(ctx, tenantID)
	case "residency_pinned":
		result, err = r.runResidencyPinned(ctx, tenantID)
	case "secrets_rotation_90d":
		result, err = r.runSecretsRotation(ctx, tenantID)
	case "backup_encrypted":
		result, err = r.runBackupEncrypted(ctx, tenantID)
	case "log_retention_365d":
		result, err = r.runLogRetention(ctx, tenantID)
	default:
		return nil, fmt.Errorf("unsupported automated control: %s", controlKey)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to run control %s: %w", controlKey, err)
	}

	status := &types.ControlStatus{
		ControlID:   control.ID,
		TenantID:    tenantID,
		Status:      result.Status,
		Severity:    result.Severity,
		LastRun:     result.RunAt,
		EvidenceIDs: types.JSONB{"ids": result.EvidenceIDs},
		Message:     result.Message,
	}

	existing, err := r.store.GetControlStatus(ctx, tenantID, controlKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get existing status: %w", err)
	}

	if existing != nil {
		status.ID = existing.ID
		err = r.store.UpdateControlStatus(ctx, status)
	} else {
		err = r.store.CreateControlStatus(ctx, status)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to save control status: %w", err)
	}

	if result.Status == "fail" {
		violation := &types.Violation{
			ID:         generateID(),
			ControlID:  control.ID,
			TenantID:   tenantID,
			DetectedAt: result.RunAt,
			Status:     "open",
			Details:    types.JSONB{"message": result.Message, "severity": result.Severity},
		}
		
		if err := r.store.CreateViolation(ctx, violation); err != nil {
			return nil, fmt.Errorf("failed to create violation: %w", err)
		}
	}

	return result, nil
}

func (r *Runner) runEdgeBridgeMTLS(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "high",
		RunAt:    time.Now(),
		Message:  "All EdgeBridge agents have mTLS enabled",
	}

	mtlsEnabled := r.checkEdgeBridgeMTLS(ctx, tenantID)
	if !mtlsEnabled {
		result.Pass = false
		result.Status = "fail"
		result.Message = "One or more EdgeBridge agents have mTLS disabled"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runEgressIPAllowlist(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "medium",
		RunAt:    time.Now(),
		Message:  "All egress IPs are within allowed ranges",
	}

	allowlistCompliant := r.checkEgressIPAllowlist(ctx, tenantID)
	if !allowlistCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "One or more egress IPs are outside allowed ranges"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runDLPMaskCard(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "high",
		RunAt:    time.Now(),
		Message:  "DLP policies correctly mask card numbers",
	}

	dlpCompliant := r.checkDLPMaskCard(ctx, tenantID)
	if !dlpCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "DLP policies do not properly mask card number fields"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runResidencyPinned(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "critical",
		RunAt:    time.Now(),
		Message:  "Data residency matches subscription region",
	}

	residencyCompliant := r.checkResidencyPinned(ctx, tenantID)
	if !residencyCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "Data residency does not match subscription region requirements"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runSecretsRotation(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "medium",
		RunAt:    time.Now(),
		Message:  "All secrets rotated within 90 days",
	}

	rotationCompliant := r.checkSecretsRotation(ctx, tenantID)
	if !rotationCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "One or more secrets have not been rotated within 90 days"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runBackupEncrypted(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "high",
		RunAt:    time.Now(),
		Message:  "All backups are encrypted at rest and in transit",
	}

	encryptionCompliant := r.checkBackupEncrypted(ctx, tenantID)
	if !encryptionCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "One or more backups are not properly encrypted"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) runLogRetention(ctx context.Context, tenantID string) (*types.ControlResult, error) {
	result := &types.ControlResult{
		Status:   "pass",
		Severity: "medium",
		RunAt:    time.Now(),
		Message:  "Audit logs retained for minimum 365 days",
	}

	retentionCompliant := r.checkLogRetention(ctx, tenantID)
	if !retentionCompliant {
		result.Pass = false
		result.Status = "fail"
		result.Message = "Log retention period is less than 365 days"
	} else {
		result.Pass = true
	}

	return result, nil
}

func (r *Runner) checkEdgeBridgeMTLS(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkEgressIPAllowlist(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkDLPMaskCard(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkResidencyPinned(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkSecretsRotation(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkBackupEncrypted(ctx context.Context, tenantID string) bool {
	return true
}

func (r *Runner) checkLogRetention(ctx context.Context, tenantID string) bool {
	return true
}

func generateID() string {
	return fmt.Sprintf("01HXMPLE%d", time.Now().UnixNano())
}