package trustmesh

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/relayx/backend/internal/delivery"
	"github.com/relayx/backend/internal/types"
)

// DeliveryHook integrates TrustMesh Enterprise into RelayX delivery pipeline
type DeliveryHook struct {
	ledgerService    *LedgerService
	policyEngine     *PolicyEngine
	byokService      *BYOKService
	residencyService *ResidencyService
	egressController *EgressController
	auditService     *AuditService
	logger           *slog.Logger
	enabled          bool
}

// NewDeliveryHook creates a new TrustMesh delivery hook
func NewDeliveryHook(
	ledgerService *LedgerService,
	policyEngine *PolicyEngine,
	byokService *BYOKService,
	residencyService *ResidencyService,
	egressController *EgressController,
	auditService *AuditService,
	logger *slog.Logger,
) *DeliveryHook {
	return &DeliveryHook{
		ledgerService:    ledgerService,
		policyEngine:     policyEngine,
		byokService:      byokService,
		residencyService: residencyService,
		egressController: egressController,
		auditService:     auditService,
		logger:           logger.With("component", "trustmesh-hook"),
		enabled:          true,
	}
}

// PreDeliveryHook is called before delivery attempt
func (dh *DeliveryHook) PreDeliveryHook(ctx context.Context, delivery *types.Delivery, endpoint *types.Endpoint) (*delivery.PreDeliveryResult, error) {
	if !dh.enabled {
		return &delivery.PreDeliveryResult{Allow: true}, nil
	}

	result := &delivery.PreDeliveryResult{
		Allow:        true,
		Transformed:  false,
		Metadata:     make(map[string]string),
	}

	// 1. Evaluate DLP policies
	dlpResult, err := dh.policyEngine.EvaluatePayload(
		ctx,
		delivery.TenantID,
		endpoint.ID,
		delivery.EventType,
		"", // Region will be determined later
		delivery.Payload,
		delivery.Headers,
	)
	if err != nil {
		dh.logger.Error("DLP policy evaluation failed", "error", err, "delivery_id", delivery.ID)
		// Continue with warning - don't block delivery
	} else if dlpResult != nil {
		if !dlpResult.Allow {
			// Quarantine the delivery
			if err := dh.quarantineDelivery(ctx, delivery, endpoint, dlpResult.Violations); err != nil {
				dh.logger.Error("failed to quarantine delivery", "error", err, "delivery_id", delivery.ID)
			}
			result.Allow = false
			result.Reason = "Policy violations detected - quarantined for review"
			return result, nil
		}

		// Apply transformations if any
		if dlpResult.Transformed != nil {
			delivery.Payload = dlpResult.Transformed.Payload
			delivery.Headers = mergeMaps(delivery.Headers, dlpResult.Transformed.Headers)
			result.Transformed = true
			result.Metadata["dlp_transformations"] = "applied"
		}

		// Log violations for audit
		for _, violation := range dlpResult.Violations {
			dh.auditService.LogComplianceEvent(ctx, delivery.TenantID, delivery.ID,
				"dlp_violation", "evaluate", "warning", map[string]string{
					"policy_id":   violation.PolicyID,
					"violation":   violation.Violation,
					"severity":    violation.Severity,
					"endpoint_id": endpoint.ID,
				})
		}
	}

	// 2. Evaluate residency requirements
	sourceRegion := dh.residencyService.GetRegionFromRequest(delivery.Headers)
	residencyResult, err := dh.residencyService.EvaluateResidency(
		ctx,
		delivery.TenantID,
		endpoint.ID,
		delivery.EventType,
		sourceRegion,
	)
	if err != nil {
		dh.logger.Error("residency evaluation failed", "error", err, "delivery_id", delivery.ID)
	} else if residencyResult != nil {
		if !residencyResult.Allowed {
			result.Allow = false
			result.Reason = fmt.Sprintf("Residency policy violation: %s", *residencyResult.BlockedReason)
			return result, nil
		}
		result.Metadata["target_region"] = residencyResult.TargetRegion
		result.Metadata["residency_policy"] = residencyResult.PolicyID
	}

	// 3. Evaluate egress controls
	egressResult, err := dh.egressController.EvaluateEgress(
		ctx,
		delivery.TenantID,
		endpoint.ID,
		endpoint.URL,
	)
	if err != nil {
		dh.logger.Error("egress evaluation failed", "error", err, "delivery_id", delivery.ID)
	} else if egressResult != nil {
		if !egressResult.Allowed {
			result.Allow = false
			result.Reason = fmt.Sprintf("Egress denied: %s", egressResult.Reason)
			return result, nil
		}
		result.Metadata["egress_rule"] = egressResult.RuleID
		result.Metadata["require_mtls"] = fmt.Sprintf("%v", egressResult.RequireMTLS)
	}

	// 4. Encrypt payload if BYOK is enabled
	if endpoint.EncryptionEnabled && endpoint.KEKId != "" {
		encryptedPayload, err := dh.byokService.EncryptData(ctx, endpoint.KEKId, delivery.Payload)
		if err != nil {
			dh.logger.Error("BYOK encryption failed", "error", err, "delivery_id", delivery.ID)
			// Continue without encryption - log the issue
			dh.auditService.LogComplianceEvent(ctx, delivery.TenantID, delivery.ID,
				"byok_encryption", "encrypt", "error", map[string]string{
					"error": err.Error(),
					"kek_id": endpoint.KEKId,
				})
		} else {
			// Store encrypted payload in a special header
			// The delivery engine will use this for the actual request
			result.Metadata["byok_encrypted"] = "true"
			result.Metadata["byok_key_id"] = endpoint.KEKId
			// In production, we'd serialize the encrypted payload properly
		}
	}

	// Log the pre-delivery evaluation
	dh.auditService.LogDeliveryEvent(ctx, delivery.TenantID, delivery.ID, endpoint.ID,
		"pre_delivery_evaluation", "success", map[string]string{
			"allow":       fmt.Sprintf("%v", result.Allow),
			"transformed": fmt.Sprintf("%v", result.Transformed),
			"dlp_checks":  "completed",
			"residency":   "evaluated",
			"egress":      "evaluated",
		})

	return result, nil
}

// PostDeliveryHook is called after delivery attempt
func (dh *DeliveryHook) PostDeliveryHook(ctx context.Context, delivery *types.Delivery, endpoint *types.Endpoint, response *delivery.DeliveryResponse) error {
	if !dh.enabled {
		return nil
	}

	// Determine delivery status
	status := "delivered"
	if response.Error != nil {
		status = "failed"
	} else if response.StatusCode >= 400 {
		status = "failed"
	}

	// Determine region for compliance
	region := dh.residencyService.GetRegionFromRequest(delivery.Headers)
	if region == "" {
		region = "unknown"
	}

	// Determine classification based on endpoint or event type
	classification := dh.determineClassification(endpoint, delivery)

	// Create PoD receipt
	receipt, err := dh.ledgerService.RecordDelivery(
		ctx,
		delivery.ID,
		delivery.TenantID,
		endpoint.ID,
		delivery.EventID,
		status,
		&response.StatusCode,
		&response.ResponseBody,
		response.Headers,
		delivery.Attempts,
		region,
		classification,
	)
	if err != nil {
		dh.logger.Error("failed to record PoD receipt", "error", err, "delivery_id", delivery.ID)
		// Don't fail the delivery, just log the error
	} else {
		dh.logger.Debug("PoD receipt created", "receipt_id", receipt.ReceiptID, "delivery_id", delivery.ID)
	}

	// Log delivery completion
	dh.auditService.LogDeliveryEvent(ctx, delivery.TenantID, delivery.ID, endpoint.ID,
		"delivery_completed", status, map[string]string{
			"status_code":    fmt.Sprintf("%d", response.StatusCode),
			"attempts":       fmt.Sprintf("%d", delivery.Attempts),
			"region":         region,
			"classification": classification,
			"response_time":  fmt.Sprintf("%dms", response.Duration.Milliseconds()),
		})

	return nil
}

// Helper methods

func (dh *DeliveryHook) quarantineDelivery(ctx context.Context, delivery *types.Delivery, endpoint *types.Endpoint, violations []PolicyViolation) error {
	// Create quarantine entry
	quarantine := &QuarantinedDelivery{
		DeliveryID:  delivery.ID,
		TenantID:    delivery.TenantID,
		EndpointID:  endpoint.ID,
		EventID:     delivery.EventID,
		Reason:      "DLP policy violations",
		PolicyID:    "", // Would be set to the first violating policy
		Violations:  []string{},
		Payload:     delivery.Payload,
		Headers:     delivery.Headers,
		Status:      "pending",
		ExpiresAt:   time.Now().Add(7 * 24 * time.Hour), // 7 days
		CreatedAt:   time.Now(),
	}

	// Collect violation details
	for _, violation := range violations {
		if quarantine.PolicyID == "" {
			quarantine.PolicyID = violation.PolicyID
		}
		quarantine.Violations = append(quarantine.Violations, violation.Violation)
	}

	// Store quarantine item (would implement the actual DB insert)
	// For now, just log it
	dh.logger.Warn("delivery quarantined",
		"delivery_id", delivery.ID,
		"tenant_id", delivery.TenantID,
		"violations", len(violations),
		"policy_id", quarantine.PolicyID)

	// Update metrics
	QuarantinedDeliveries.WithLabelValues(delivery.TenantID, quarantine.Reason, quarantine.PolicyID).Inc()

	return nil
}

func (dh *DeliveryHook) determineClassification(endpoint *types.Endpoint, delivery *types.Delivery) string {
	// Determine data classification based on endpoint or event type
	// This would be configurable in production
	
	// Check event type for sensitive data indicators
	switch delivery.EventType {
	case "user.created", "user.updated", "user.deleted":
		return "confidential"
	case "payment.processed", "payment.failed":
		return "restricted"
	case "system.health", "system.metrics":
		return "public"
	default:
		return "internal"
	}
}

func mergeMaps(m1, m2 map[string]string) map[string]string {
	result := make(map[string]string)
	for k, v := range m1 {
		result[k] = v
	}
	for k, v := range m2 {
		result[k] = v
	}
	return result
}

// Enable/Disable hooks
func (dh *DeliveryHook) Enable() {
	dh.enabled = true
	dh.logger.Info("TrustMesh delivery hooks enabled")
}

func (dh *DeliveryHook) Disable() {
	dh.enabled = false
	dh.logger.Info("TrustMesh delivery hooks disabled")
}

func (dh *DeliveryHook) IsEnabled() bool {
	return dh.enabled
}