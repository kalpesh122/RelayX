package pack

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jung-kurt/gofpdf"
	
	"github.com/RelayX/Backend/pkg/comp/types"
)

type Builder struct {
	store   PackStore
	anchor  AnchorClient
	signer  string
}

type PackStore interface {
	GetFramework(ctx context.Context, key string) (*types.Framework, error)
	GetControls(ctx context.Context, frameworkKey string) ([]types.Control, error)
	GetComplianceStatus(ctx context.Context, tenantID string) ([]types.ControlStatus, error)
	GetEvidence(ctx context.Context, evidenceID string) (*types.Evidence, error)
	CreateAuditPack(ctx context.Context, ap *types.AuditPack) error
}

type AnchorClient interface {
	AnchorHash(ctx context.Context, sha256Hash string, meta map[string]interface{}) (string, error)
}

type CoverageMatrix struct {
	Framework    *types.Framework
	Controls     []ControlCoverage
	OverallScore float64
	GeneratedAt  time.Time
}

type ControlCoverage struct {
	Control       *types.Control
	Status        *types.ControlStatus
	Evidence      []*types.Evidence
	MappingWeight float64
}

func New(store PackStore, anchor AnchorClient, signer string) *Builder {
	return &Builder{
		store:  store,
		anchor: anchor,
		signer: signer,
	}
}

func (b *Builder) BuildAuditPack(ctx context.Context, tenantID, frameworkKey string, periodStart, periodEnd time.Time) (*types.AuditPack, error) {
	framework, err := b.store.GetFramework(ctx, frameworkKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get framework: %w", err)
	}
	if framework == nil {
		return nil, fmt.Errorf("framework not found: %s", frameworkKey)
	}

	controls, err := b.store.GetControls(ctx, frameworkKey)
	if err != nil {
		return nil, fmt.Errorf("failed to get controls: %w", err)
	}

	allStatus, err := b.store.GetComplianceStatus(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get compliance status: %w", err)
	}

	statusMap := make(map[string]*types.ControlStatus)
	for i, status := range allStatus {
		if status.LastRun.After(periodStart) && status.LastRun.Before(periodEnd) {
			statusMap[status.ControlID] = &allStatus[i]
		}
	}

	matrix, err := b.buildCoverageMatrix(ctx, framework, controls, statusMap)
	if err != nil {
		return nil, fmt.Errorf("failed to build coverage matrix: %w", err)
	}

	pdfData, err := b.generatePDF(matrix)
	if err != nil {
		return nil, fmt.Errorf("failed to generate PDF: %w", err)
	}

	zipData, err := b.generateZIP(ctx, matrix)
	if err != nil {
		return nil, fmt.Errorf("failed to generate ZIP: %w", err)
	}

	combined := append(pdfData, zipData...)
	hash := sha256.Sum256(combined)

	var anchorRef *string
	if b.anchor != nil {
		ref, err := b.anchor.AnchorHash(ctx, fmt.Sprintf("%x", hash), map[string]interface{}{
			"tenant_id":    tenantID,
			"framework":    frameworkKey,
			"period_start": periodStart.Unix(),
			"period_end":   periodEnd.Unix(),
			"signer":       b.signer,
		})
		if err == nil {
			anchorRef = &ref
		}
	}

	packID := generateID()

	auditPack := &types.AuditPack{
		ID:           packID,
		TenantID:     tenantID,
		FrameworkKey: frameworkKey,
		PeriodStart:  periodStart,
		PeriodEnd:    periodEnd,
		URLZIP:       fmt.Sprintf("audit-packs/%s/%s.zip", tenantID, packID),
		URLPDF:       fmt.Sprintf("audit-packs/%s/%s.pdf", tenantID, packID),
		HashSHA256:   hash[:],
		Anchored:     anchorRef != nil,
		AnchorRef:    anchorRef,
	}

	if err := b.store.CreateAuditPack(ctx, auditPack); err != nil {
		return nil, fmt.Errorf("failed to save audit pack: %w", err)
	}

	return auditPack, nil
}

func (b *Builder) buildCoverageMatrix(ctx context.Context, framework *types.Framework, controls []types.Control, statusMap map[string]*types.ControlStatus) (*CoverageMatrix, error) {
	matrix := &CoverageMatrix{
		Framework:   framework,
		Controls:    []ControlCoverage{},
		GeneratedAt: time.Now(),
	}

	var totalWeight, passedWeight float64

	for _, control := range controls {
		coverage := ControlCoverage{
			Control:       &control,
			Status:        statusMap[control.ID],
			Evidence:      []*types.Evidence{},
			MappingWeight: b.getControlWeight(control.Mapping, framework.Key),
		}

		if coverage.Status != nil && len(coverage.Status.EvidenceIDs) > 0 {
			if ids, ok := coverage.Status.EvidenceIDs["ids"].([]interface{}); ok {
				for _, id := range ids {
					if idStr, ok := id.(string); ok {
						evidence, err := b.store.GetEvidence(ctx, idStr)
						if err == nil && evidence != nil {
							coverage.Evidence = append(coverage.Evidence, evidence)
						}
					}
				}
			}
		}

		matrix.Controls = append(matrix.Controls, coverage)

		totalWeight += coverage.MappingWeight
		if coverage.Status != nil && coverage.Status.Status == "pass" {
			passedWeight += coverage.MappingWeight
		}
	}

	if totalWeight > 0 {
		matrix.OverallScore = passedWeight / totalWeight
	}

	return matrix, nil
}

func (b *Builder) getControlWeight(mapping types.JSONB, frameworkKey string) float64 {
	if mappings, ok := mapping["mappings"].([]interface{}); ok {
		for _, m := range mappings {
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

func (b *Builder) generatePDF(matrix *CoverageMatrix) ([]byte, error) {
	pdf := gofpdf.New("P", "mm", "A4", "")
	pdf.AddPage()

	pdf.SetFont("Arial", "B", 16)
	pdf.Cell(0, 10, fmt.Sprintf("Compliance Audit Pack - %s", matrix.Framework.Name))
	pdf.Ln(15)

	pdf.SetFont("Arial", "", 12)
	pdf.Cell(0, 8, fmt.Sprintf("Generated: %s", matrix.GeneratedAt.Format("2006-01-02 15:04:05 UTC")))
	pdf.Ln(8)
	pdf.Cell(0, 8, fmt.Sprintf("Overall Score: %.2f%%", matrix.OverallScore*100))
	pdf.Ln(15)

	pdf.SetFont("Arial", "B", 14)
	pdf.Cell(0, 10, "Control Coverage Matrix")
	pdf.Ln(12)

	pdf.SetFont("Arial", "B", 10)
	pdf.CellFormat(60, 8, "Control", "1", 0, "C", false, 0, "")
	pdf.CellFormat(25, 8, "Status", "1", 0, "C", false, 0, "")
	pdf.CellFormat(25, 8, "Severity", "1", 0, "C", false, 0, "")
	pdf.CellFormat(30, 8, "Last Run", "1", 0, "C", false, 0, "")
	pdf.CellFormat(20, 8, "Evidence", "1", 0, "C", false, 0, "")
	pdf.Ln(8)

	pdf.SetFont("Arial", "", 9)
	for _, coverage := range matrix.Controls {
		pdf.CellFormat(60, 6, b.truncate(coverage.Control.Title, 30), "1", 0, "L", false, 0, "")
		
		status := "unknown"
		severity := "low"
		lastRun := "never"
		evidenceCount := "0"

		if coverage.Status != nil {
			status = coverage.Status.Status
			severity = coverage.Status.Severity
			lastRun = coverage.Status.LastRun.Format("2006-01-02")
			evidenceCount = fmt.Sprintf("%d", len(coverage.Evidence))
		}

		pdf.CellFormat(25, 6, status, "1", 0, "C", false, 0, "")
		pdf.CellFormat(25, 6, severity, "1", 0, "C", false, 0, "")
		pdf.CellFormat(30, 6, lastRun, "1", 0, "C", false, 0, "")
		pdf.CellFormat(20, 6, evidenceCount, "1", 0, "C", false, 0, "")
		pdf.Ln(6)
	}

	pdf.Ln(10)
	pdf.SetFont("Arial", "", 8)
	pdf.Cell(0, 5, fmt.Sprintf("Generated by %s", b.signer))

	var buf bytes.Buffer
	err := pdf.Output(&buf)
	return buf.Bytes(), err
}

func (b *Builder) generateZIP(ctx context.Context, matrix *CoverageMatrix) ([]byte, error) {
	var buf bytes.Buffer
	zipWriter := zip.NewWriter(&buf)

	summaryContent := b.generateSummary(matrix)
	summaryWriter, err := zipWriter.Create("summary.txt")
	if err != nil {
		return nil, err
	}
	summaryWriter.Write([]byte(summaryContent))

	matrixWriter, err := zipWriter.Create("coverage_matrix.csv")
	if err != nil {
		return nil, err
	}
	matrixContent := b.generateCSV(matrix)
	matrixWriter.Write([]byte(matrixContent))

	evidenceIndex := 1
	for _, coverage := range matrix.Controls {
		for _, evidence := range coverage.Evidence {
			filename := fmt.Sprintf("evidence/%03d_%s_%s.txt", evidenceIndex, coverage.Control.Key, evidence.Kind)
			evidenceWriter, err := zipWriter.Create(filename)
			if err != nil {
				continue
			}

			content := fmt.Sprintf("Evidence ID: %s\nKind: %s\nSource: %s\nCaptured: %s\nHash: %x\nURL: %s\n",
				evidence.ID, evidence.Kind, evidence.Source, 
				evidence.CapturedAt.Format(time.RFC3339),
				evidence.HashSHA256, evidence.URL)

			evidenceWriter.Write([]byte(content))
			evidenceIndex++
		}
	}

	err = zipWriter.Close()
	return buf.Bytes(), err
}

func (b *Builder) generateSummary(matrix *CoverageMatrix) string {
	var sb strings.Builder
	
	sb.WriteString(fmt.Sprintf("Compliance Summary - %s\n", matrix.Framework.Name))
	sb.WriteString(strings.Repeat("=", 50) + "\n\n")
	sb.WriteString(fmt.Sprintf("Generated: %s\n", matrix.GeneratedAt.Format(time.RFC3339)))
	sb.WriteString(fmt.Sprintf("Overall Score: %.2f%%\n\n", matrix.OverallScore*100))
	
	passingCount := 0
	failingCount := 0
	unknownCount := 0
	
	for _, coverage := range matrix.Controls {
		if coverage.Status == nil {
			unknownCount++
		} else {
			switch coverage.Status.Status {
			case "pass":
				passingCount++
			case "fail":
				failingCount++
			default:
				unknownCount++
			}
		}
	}
	
	sb.WriteString(fmt.Sprintf("Controls Summary:\n"))
	sb.WriteString(fmt.Sprintf("- Passing: %d\n", passingCount))
	sb.WriteString(fmt.Sprintf("- Failing: %d\n", failingCount))
	sb.WriteString(fmt.Sprintf("- Unknown: %d\n", unknownCount))
	sb.WriteString(fmt.Sprintf("- Total: %d\n\n", len(matrix.Controls)))
	
	if failingCount > 0 {
		sb.WriteString("Failing Controls:\n")
		for _, coverage := range matrix.Controls {
			if coverage.Status != nil && coverage.Status.Status == "fail" {
				sb.WriteString(fmt.Sprintf("- %s (%s)\n", coverage.Control.Title, coverage.Status.Severity))
			}
		}
		sb.WriteString("\n")
	}
	
	sb.WriteString(fmt.Sprintf("Generated by %s\n", b.signer))
	
	return sb.String()
}

func (b *Builder) generateCSV(matrix *CoverageMatrix) string {
	var sb strings.Builder
	
	sb.WriteString("Control Key,Control Title,Status,Severity,Last Run,Evidence Count,Message\n")
	
	for _, coverage := range matrix.Controls {
		status := "unknown"
		severity := "low"
		lastRun := ""
		message := ""
		evidenceCount := 0
		
		if coverage.Status != nil {
			status = coverage.Status.Status
			severity = coverage.Status.Severity
			lastRun = coverage.Status.LastRun.Format("2006-01-02 15:04:05")
			message = strings.ReplaceAll(coverage.Status.Message, ",", ";")
			evidenceCount = len(coverage.Evidence)
		}
		
		sb.WriteString(fmt.Sprintf("%s,%s,%s,%s,%s,%d,%s\n",
			coverage.Control.Key,
			strings.ReplaceAll(coverage.Control.Title, ",", ";"),
			status,
			severity,
			lastRun,
			evidenceCount,
			message))
	}
	
	return sb.String()
}

func (b *Builder) truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}

func generateID() string {
	return fmt.Sprintf("01HXMPLE%d", time.Now().UnixNano())
}