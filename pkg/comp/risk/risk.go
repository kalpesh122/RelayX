package risk

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RelayX/Backend/pkg/comp/types"
)

type Calculator struct {
	store RiskStore
}

type RiskStore interface {
	GetFrameworks(ctx context.Context) ([]types.Framework, error)
	GetControls(ctx context.Context, frameworkKey string) ([]types.Control, error)
	GetComplianceStatus(ctx context.Context, tenantID string) ([]types.ControlStatus, error)
	GetViolations(ctx context.Context, tenantID string, status string) ([]types.Violation, error)
	GetExpiringEvidence(ctx context.Context, tenantID string, withinDays int) ([]types.Evidence, error)
}

type FrameworkScore struct {
	Framework    string  `json:"framework"`
	Score        float64 `json:"score"`
	PassingCount int     `json:"passing_count"`
	TotalCount   int     `json:"total_count"`
	FailingCount int     `json:"failing_count"`
}

func New(store RiskStore) *Calculator {
	return &Calculator{store: store}
}

func (r *Calculator) CalculateComplianceScore(ctx context.Context, tenantID string) (map[string]float64, error) {
	frameworks, err := r.store.GetFrameworks(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get frameworks: %w", err)
	}

	allStatus, err := r.store.GetComplianceStatus(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get compliance status: %w", err)
	}

	statusByControl := make(map[string]*types.ControlStatus)
	for i, status := range allStatus {
		statusByControl[status.ControlID] = &allStatus[i]
	}

	scores := make(map[string]float64)

	for _, framework := range frameworks {
		score, err := r.calculateFrameworkScore(ctx, framework.Key, statusByControl)
		if err != nil {
			continue
		}
		scores[framework.Key] = score
	}

	return scores, nil
}

func (r *Calculator) calculateFrameworkScore(ctx context.Context, frameworkKey string, statusByControl map[string]*types.ControlStatus) (float64, error) {
	controls, err := r.store.GetControls(ctx, frameworkKey)
	if err != nil {
		return 0, fmt.Errorf("failed to get controls for framework %s: %w", frameworkKey, err)
	}

	if len(controls) == 0 {
		return 1.0
	}

	var totalWeight, passedWeight float64

	for _, control := range controls {
		weight := r.getControlWeight(control.Mapping, frameworkKey)
		totalWeight += weight

		if status, exists := statusByControl[control.ID]; exists {
			if status.Status == "pass" {
				passedWeight += weight
			} else if status.Status == "warn" {
				passedWeight += weight * 0.7
			}
		}
	}

	if totalWeight == 0 {
		return 0
	}

	return passedWeight / totalWeight, nil
}

func (r *Calculator) getControlWeight(mapping types.JSONB, frameworkKey string) float64 {
	if mappingArray, ok := mapping.([]interface{}); ok {
		for _, m := range mappingArray {
			if mMap, ok := m.(map[string]interface{}); ok {
				if fwKey, ok := mMap["framework_key"].(string); ok && fwKey == frameworkKey {
					if weight, ok := mMap["weight"].(float64); ok {
						return weight
					}
				}
			}
		}
	}
	return 1.0
}

func (r *Calculator) GetComplianceSummary(ctx context.Context, tenantID string) (*types.ComplianceSummary, error) {
	scores, err := r.CalculateComplianceScore(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to calculate scores: %w", err)
	}

	violations, err := r.store.GetViolations(ctx, tenantID, "open")
	if err != nil {
		return nil, fmt.Errorf("failed to get violations: %w", err)
	}

	expiringEvidence, err := r.store.GetExpiringEvidence(ctx, tenantID, 30)
	if err != nil {
		return nil, fmt.Errorf("failed to get expiring evidence: %w", err)
	}

	summary := &types.ComplianceSummary{
		Scores:         scores,
		OpenViolations: len(violations),
		NextExpiries:   expiringEvidence,
		LastUpdated:    time.Now(),
	}

	return summary, nil
}

func (r *Calculator) GetFrameworkCoverage(ctx context.Context, tenantID string) ([]types.FrameworkCoverage, error) {
	frameworks, err := r.store.GetFrameworks(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get frameworks: %w", err)
	}

	allStatus, err := r.store.GetComplianceStatus(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get compliance status: %w", err)
	}

	statusByControl := make(map[string]*types.ControlStatus)
	for i, status := range allStatus {
		statusByControl[status.ControlID] = &allStatus[i]
	}

	var coverage []types.FrameworkCoverage

	for _, framework := range frameworks {
		controls, err := r.store.GetControls(ctx, framework.Key)
		if err != nil {
			continue
		}

		passingCount := 0
		totalCount := len(controls)

		for _, control := range controls {
			if status, exists := statusByControl[control.ID]; exists && status.Status == "pass" {
				passingCount++
			}
		}

		coveragePct := 0.0
		if totalCount > 0 {
			coveragePct = float64(passingCount) / float64(totalCount) * 100
		}

		coverage = append(coverage, types.FrameworkCoverage{
			FrameworkKey: framework.Key,
			Name:         framework.Name,
			CoveragePct:  coveragePct,
			PassingCount: passingCount,
			TotalCount:   totalCount,
		})
	}

	return coverage, nil
}

func (r *Calculator) GetControlsWithStatus(ctx context.Context, tenantID, frameworkKey string) ([]types.ControlWithStatus, error) {
	controls, err := r.store.GetControls(ctx, frameworkKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get controls: %w", err)
	}

	allStatus, err := r.store.GetComplianceStatus(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get compliance status: %w", err)
	}

	statusByControl := make(map[string]*types.ControlStatus)
	for i, status := range allStatus {
		statusByControl[status.ControlID] = &allStatus[i]
	}

	var result []types.ControlWithStatus

	for _, control := range controls {
		controlWithStatus := types.ControlWithStatus{
			Control: control,
		}

		if status, exists := statusByControl[control.ID]; exists {
			controlWithStatus.Status = status.Status
			controlWithStatus.Severity = status.Severity
			controlWithStatus.LastRun = &status.LastRun
			controlWithStatus.NextDue = status.NextDue
			controlWithStatus.Message = status.Message

			if evidenceIDs, ok := status.EvidenceIDs["ids"].([]interface{}); ok {
				for _, id := range evidenceIDs {
					if idStr, ok := id.(string); ok {
						controlWithStatus.EvidenceIDs = append(controlWithStatus.EvidenceIDs, idStr)
					}
				}
			}
		}

		result = append(result, controlWithStatus)
	}

	return result, nil
}

func (r *Calculator) AssessRiskLevel(ctx context.Context, tenantID string) (string, []string, error) {
	allStatus, err := r.store.GetComplianceStatus(ctx, tenantID)
	if err != nil {
		return "", nil, fmt.Errorf("failed to get compliance status: %w", err)
	}

	criticalFailures := 0
	highFailures := 0
	mediumFailures := 0
	var riskFactors []string

	for _, status := range allStatus {
		if status.Status == "fail" {
			switch status.Severity {
			case "critical":
				criticalFailures++
				riskFactors = append(riskFactors, fmt.Sprintf("Critical control failure: %s", r.truncateMessage(status.Message)))
			case "high":
				highFailures++
				if len(riskFactors) < 10 {
					riskFactors = append(riskFactors, fmt.Sprintf("High severity failure: %s", r.truncateMessage(status.Message)))
				}
			case "medium":
				mediumFailures++
			}
		}
	}

	violations, err := r.store.GetViolations(ctx, tenantID, "open")
	if err == nil && len(violations) > 5 {
		riskFactors = append(riskFactors, fmt.Sprintf("%d open violations", len(violations)))
	}

	expiringEvidence, err := r.store.GetExpiringEvidence(ctx, tenantID, 7)
	if err == nil && len(expiringEvidence) > 3 {
		riskFactors = append(riskFactors, fmt.Sprintf("%d evidence items expiring within 7 days", len(expiringEvidence)))
	}

	riskLevel := "low"
	if criticalFailures > 0 {
		riskLevel = "critical"
	} else if highFailures > 2 {
		riskLevel = "high"
	} else if highFailures > 0 || mediumFailures > 5 {
		riskLevel = "medium"
	}

	return riskLevel, riskFactors, nil
}

func (r *Calculator) truncateMessage(message string) string {
	if len(message) > 80 {
		return strings.TrimSpace(message[:80]) + "..."
	}
	return message
}

