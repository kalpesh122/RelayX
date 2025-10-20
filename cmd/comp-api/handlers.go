package main

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	
	"github.com/relayx/pkg/comp/types"
)

func (s *ComplianceServer) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status":    "ok",
		"service":   "comp-api",
		"timestamp": time.Now().Unix(),
	})
}

func (s *ComplianceServer) readyCheck(c *gin.Context) {
	if err := s.DB.Ping(c.Request.Context()); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not ready", "error": "database unavailable"})
		return
	}
	
	c.JSON(http.StatusOK, gin.H{"status": "ready"})
}

func (s *ComplianceServer) getFrameworks(c *gin.Context) {
	frameworks, err := s.store.GetFrameworks(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	coverage, err := s.risk.GetFrameworkCoverage(c.Request.Context(), c.Query("tenant_id"))
	if err == nil {
		coverageMap := make(map[string]float64)
		for _, cov := range coverage {
			coverageMap[cov.FrameworkKey] = cov.CoveragePct
		}
		
		result := make([]gin.H, len(frameworks))
		for i, fw := range frameworks {
			result[i] = gin.H{
				"key":          fw.Key,
				"name":         fw.Name,
				"coverage_pct": coverageMap[fw.Key],
			}
		}
		
		c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, result))
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, frameworks))
}

func (s *ComplianceServer) getControls(c *gin.Context) {
	frameworkKey := c.Query("framework")
	tenantID := c.Query("tenant_id")
	
	if frameworkKey != "" && tenantID != "" {
		controls, err := s.risk.GetControlsWithStatus(c.Request.Context(), tenantID, frameworkKey)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, controls))
		return
	}
	
	controls, err := s.store.GetControls(c.Request.Context(), frameworkKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, controls))
}

func (s *ComplianceServer) runControl(c *gin.Context) {
	controlKey := c.Param("key")
	tenantID := c.Query("tenant_id")
	
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	result, err := s.controls.RunControl(c.Request.Context(), tenantID, controlKey)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	response := gin.H{
		"status":       result.Status,
		"evidence_ids": result.EvidenceIDs,
		"message":      result.Message,
		"run_at":       result.RunAt,
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *ComplianceServer) getStatusSummary(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	summary, err := s.risk.GetComplianceSummary(c.Request.Context(), tenantID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, summary))
}

func (s *ComplianceServer) getViolations(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	status := c.Query("status")
	violations, err := s.store.GetViolations(c.Request.Context(), tenantID, status)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, violations))
}

func (s *ComplianceServer) getPolicies(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	var active *bool
	if activeStr := c.Query("active"); activeStr != "" {
		if activeBool, err := strconv.ParseBool(activeStr); err == nil {
			active = &activeBool
		}
	}
	
	policies, err := s.store.GetPolicies(c.Request.Context(), tenantID, active)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, policies))
}

func (s *ComplianceServer) updatePolicy(c *gin.Context) {
	policyID := c.Param("id")
	tenantID := c.Query("tenant_id")
	
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	var req struct {
		JSON   types.JSONB `json:"json"`
		Active bool        `json:"active"`
	}
	
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	policy := &types.Policy{
		ID:       policyID,
		TenantID: tenantID,
		JSON:     req.JSON,
		Active:   req.Active,
	}
	
	if err := s.store.UpdatePolicy(c.Request.Context(), policy); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, gin.H{"status": "updated"})
}

func (s *ComplianceServer) preflight(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	var req types.PreflightRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	response, err := s.policy.EvaluatePreflight(c.Request.Context(), tenantID, req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *ComplianceServer) collectEvidence(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id required"})
		return
	}
	
	var req types.CollectEvidenceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusNotImplemented, gin.H{"error": "evidence collection not implemented"})
}

func (s *ComplianceServer) getEvidence(c *gin.Context) {
	evidenceID := c.Param("id")
	
	evidence, err := s.store.GetEvidence(c.Request.Context(), evidenceID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if evidence == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "evidence not found"})
		return
	}
	
	signedURL, err := s.evidence.GetSignedURL(c.Request.Context(), evidenceID, time.Hour)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	response := gin.H{
		"signed_url": signedURL,
		"meta":       evidence.Meta,
		"hash":       evidence.HashSHA256,
		"expires_at": evidence.ExpiresAt,
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, response))
}

func (s *ComplianceServer) createAuditPack(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	var req types.CreateAuditPackRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	periodStart := time.Now().AddDate(0, -3, 0)
	periodEnd := time.Now()
	
	if req.Since != nil {
		periodStart = *req.Since
	}
	if req.Until != nil {
		periodEnd = *req.Until
	}
	
	auditPack, err := s.pack.BuildAuditPack(c.Request.Context(), tenantID, req.Framework, periodStart, periodEnd)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	response := types.CreateAuditPackResponse{
		PackID:    auditPack.ID,
		URLPDF:    auditPack.URLPDF,
		URLZIP:    auditPack.URLZIP,
		Hash:      string(auditPack.HashSHA256),
		Anchored:  auditPack.Anchored,
		AnchorRef: auditPack.AnchorRef,
	}
	
	c.JSON(http.StatusCreated, response)
}

func (s *ComplianceServer) getAuditPack(c *gin.Context) {
	packID := c.Param("id")
	
	auditPack, err := s.store.GetAuditPack(c.Request.Context(), packID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if auditPack == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "audit pack not found"})
		return
	}
	
	c.JSON(http.StatusOK, s.auth.ApplyAuditScope(c, auditPack))
}

func (s *ComplianceServer) getVendors(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"error": "vendors not implemented"})
}

func (s *ComplianceServer) createVendor(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"error": "vendor creation not implemented"})
}

func (s *ComplianceServer) createDPIA(c *gin.Context) {
	c.JSON(http.StatusNotImplemented, gin.H{"error": "DPIA creation not implemented"})
}

func (s *ComplianceServer) createAuditorSession(c *gin.Context) {
	tenantID := c.Query("tenant_id")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	var req types.CreateAuditorSessionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	maxHours := 72
	if maxHoursEnv := os.Getenv("MAX_AUDITOR_SESSION_HOURS"); maxHoursEnv != "" {
		if hours, err := strconv.Atoi(maxHoursEnv); err == nil {
			maxHours = hours
		}
	}
	
	if time.Until(req.ExpiresAt) > time.Duration(maxHours)*time.Hour {
		req.ExpiresAt = time.Now().Add(time.Duration(maxHours) * time.Hour)
	}
	
	sessionID := generateSessionID()
	
	token, err := s.auth.GenerateAuditorToken(sessionID, tenantID, req.Scope, req.ExpiresAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to generate token"})
		return
	}
	
	tokenHash := sha256.Sum256([]byte(token))
	
	session := &types.AuditorSession{
		ID:        sessionID,
		TenantID:  tenantID,
		Scope:     req.Scope,
		TokenHash: tokenHash[:],
		ExpiresAt: req.ExpiresAt,
		CreatedBy: "api-user",
	}
	
	if err := s.store.CreateAuditorSession(c.Request.Context(), session); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	baseURL := os.Getenv("API_BASE_URL")
	if baseURL == "" {
		baseURL = "http://localhost:8080"
	}
	
	response := types.CreateAuditorSessionResponse{
		SessionID: sessionID,
		MagicLink: baseURL + "/v1/compliance/audit?token=" + token,
		ExpiresAt: req.ExpiresAt,
	}
	
	c.JSON(http.StatusCreated, response)
}

func (s *ComplianceServer) deleteAuditorSession(c *gin.Context) {
	sessionID := c.Param("id")
	tenantID := c.Query("tenant_id")
	
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "tenant_id query parameter required"})
		return
	}
	
	if err := s.store.DeleteAuditorSession(c.Request.Context(), sessionID, tenantID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func generateSessionID() string {
	return fmt.Sprintf("cs_%d", time.Now().UnixNano())
}

