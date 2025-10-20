package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"

	"github.com/relayx/backend/pkg/contract/types"
)

// Schema handlers

func (s *Server) createSchema(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetHeader("X-Tenant-ID")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "X-Tenant-ID header required"})
		return
	}

	var req types.CreateSchemaRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Create schema
	schema, err := s.store.CreateSchema(ctx, tenantID, req.Type, req.Format)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create schema"})
		return
	}

	// Create initial version
	version := 1
	compatibility := req.Compatibility
	if compatibility == "" {
		compatibility = "backward"
	}

	schemaVersion, err := s.store.CreateSchemaVersion(ctx, schema.ID, version, req.JSONSchema, compatibility)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create schema version"})
		return
	}

	c.JSON(http.StatusCreated, types.CreateSchemaResponse{
		SchemaID: schema.ID,
		Version:  schemaVersion.Version,
	})
}

func (s *Server) getSchema(c *gin.Context) {
	ctx := c.Request.Context()
	schemaID := c.Param("schema_id")

	schema, err := s.store.GetSchema(ctx, schemaID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "schema not found"})
		return
	}

	c.JSON(http.StatusOK, schema)
}

func (s *Server) createSchemaVersion(c *gin.Context) {
	ctx := c.Request.Context()
	schemaID := c.Param("schema_id")

	var req types.CreateVersionRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Validate compatibility if specified
	if req.Compatibility != "" {
		if err := s.compiler.ValidateSchemaCompatibility(ctx, schemaID, req.Version, req.JSONSchema, req.Compatibility); err != nil {
			c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
			return
		}
	}

	// Create version
	version, err := s.store.CreateSchemaVersion(ctx, schemaID, req.Version, req.JSONSchema, req.Compatibility)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create schema version"})
		return
	}

	// Invalidate schema cache
	s.compiler.InvalidateCache(ctx, schemaID)

	c.JSON(http.StatusCreated, version)
}

func (s *Server) listSchemaVersions(c *gin.Context) {
	ctx := c.Request.Context()
	schemaID := c.Param("schema_id")

	versions, err := s.store.ListSchemaVersions(ctx, schemaID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list schema versions"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"versions": versions})
}

func (s *Server) getSchemaVersion(c *gin.Context) {
	ctx := c.Request.Context()
	schemaID := c.Param("schema_id")
	versionStr := c.Param("version")

	version, err := strconv.Atoi(versionStr)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid version number"})
		return
	}

	schemaVersion, err := s.store.GetSchemaVersion(ctx, schemaID, version)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "schema version not found"})
		return
	}

	c.JSON(http.StatusOK, schemaVersion)
}

// Version map handlers

func (s *Server) createVersionMap(c *gin.Context) {
	ctx := c.Request.Context()

	var req types.CreateVersionMapRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	versionMap, err := s.store.CreateVersionMap(ctx, req.SchemaID, req.FromVersion, req.ToVersion, req.Map)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create version map"})
		return
	}

	c.JSON(http.StatusCreated, versionMap)
}

func (s *Server) getVersionMap(c *gin.Context) {
	ctx := c.Request.Context()
	mapID := c.Param("map_id")

	versionMap, err := s.store.GetVersionMap(ctx, mapID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "version map not found"})
		return
	}

	c.JSON(http.StatusOK, versionMap)
}

// Consumer contract handlers

func (s *Server) createConsumerContract(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetHeader("X-Tenant-ID")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "X-Tenant-ID header required"})
		return
	}

	var req types.CreateConsumerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	contract, err := s.store.CreateConsumerContract(ctx, tenantID, req.SubscriptionID, req.SchemaID, req.AcceptMin, req.AcceptMax, req.Constraints)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create consumer contract"})
		return
	}

	c.JSON(http.StatusCreated, contract)
}

func (s *Server) getConsumerContract(c *gin.Context) {
	ctx := c.Request.Context()
	subscriptionID := c.Param("subscription_id")

	contract, err := s.store.GetConsumerContract(ctx, subscriptionID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "consumer contract not found"})
		return
	}

	c.JSON(http.StatusOK, contract)
}

// Policy handlers

func (s *Server) updateContractPolicy(c *gin.Context) {
	ctx := c.Request.Context()
	subscriptionID := c.Param("subscription_id")

	var req types.UpdatePolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	policy := &types.ContractPolicy{
		SubscriptionID:      subscriptionID,
		Mode:               req.Mode,
		ActiveSchemaVersion: req.ActiveSchemaVersion,
		MapID:              req.MapID,
		ShadowEndpoint:     req.ShadowEndpoint,
	}

	if err := s.store.UpsertContractPolicy(ctx, policy); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update contract policy"})
		return
	}

	c.JSON(http.StatusOK, policy)
}

func (s *Server) getContractPolicy(c *gin.Context) {
	ctx := c.Request.Context()
	subscriptionID := c.Param("subscription_id")

	policy, err := s.store.GetContractPolicy(ctx, subscriptionID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "contract policy not found"})
		return
	}

	c.JSON(http.StatusOK, policy)
}

// Validation handlers

func (s *Server) validatePayload(c *gin.Context) {
	ctx := c.Request.Context()
	subscriptionID := c.Param("subscription_id")

	var payload json.RawMessage
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON payload"})
		return
	}

	decision, err := s.validator.ValidatePayload(ctx, subscriptionID, payload)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "validation failed"})
		return
	}

	c.JSON(http.StatusOK, decision)
}

// Canary handlers

func (s *Server) createCanary(c *gin.Context) {
	ctx := c.Request.Context()

	var req types.CreateCanaryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Default steps if none provided
	steps := req.Steps
	if len(steps) == 0 {
		steps = []types.CanaryStep{
			{Percent: 10, DurationS: 300},  // 10% for 5 minutes
			{Percent: 50, DurationS: 600},  // 50% for 10 minutes
			{Percent: 100, DurationS: 600}, // 100% for 10 minutes
		}
	}

	canaryRollout, err := s.canary.StartCanary(ctx, req.SubscriptionID, req.TargetVersion, steps, req.Thresholds)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start canary"})
		return
	}

	c.JSON(http.StatusCreated, canaryRollout)
}

func (s *Server) getCanary(c *gin.Context) {
	ctx := c.Request.Context()
	canaryID := c.Param("canary_id")

	canaryRollout, err := s.canary.GetCanaryStatus(ctx, canaryID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "canary not found"})
		return
	}

	c.JSON(http.StatusOK, canaryRollout)
}

func (s *Server) pauseCanary(c *gin.Context) {
	ctx := c.Request.Context()
	canaryID := c.Param("canary_id")

	if err := s.canary.PauseCanary(ctx, canaryID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to pause canary"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "paused"})
}

func (s *Server) resumeCanary(c *gin.Context) {
	ctx := c.Request.Context()
	canaryID := c.Param("canary_id")

	if err := s.canary.ResumeCanary(ctx, canaryID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to resume canary"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "resumed"})
}

// Simulation handlers

func (s *Server) createSimulation(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.GetHeader("X-Tenant-ID")
	if tenantID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "X-Tenant-ID header required"})
		return
	}

	var req types.CreateSimRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	sampleRate := 1.0
	if req.SampleRate != nil {
		sampleRate = *req.SampleRate
	}

	job, err := s.simulator.StartSimulation(ctx, tenantID, req.SchemaID, req.Version, req.Since, req.Until, sampleRate)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to start simulation"})
		return
	}

	c.JSON(http.StatusCreated, job)
}

func (s *Server) getSimulation(c *gin.Context) {
	ctx := c.Request.Context()
	jobID := c.Param("job_id")

	job, err := s.simulator.GetSimulationStatus(ctx, jobID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "simulation not found"})
		return
	}

	c.JSON(http.StatusOK, job)
}

// Metrics handlers

func (s *Server) getMetrics(c *gin.Context) {
	ctx := c.Request.Context()
	subscriptionID := c.Param("subscription_id")

	// Parse time window
	window := c.DefaultQuery("window", "24h")
	var since time.Time

	switch window {
	case "1h":
		since = time.Now().Add(-1 * time.Hour)
	case "24h":
		since = time.Now().Add(-24 * time.Hour)
	case "7d":
		since = time.Now().Add(-7 * 24 * time.Hour)
	case "30d":
		since = time.Now().Add(-30 * 24 * time.Hour)
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid window parameter"})
		return
	}

	metrics, err := s.store.GetMetrics(ctx, subscriptionID, since)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get metrics"})
		return
	}

	// Aggregate metrics
	totals := make(map[string]int)
	for _, metric := range metrics {
		totals["total"] += metric.Total
		totals["ok"] += metric.OK
		totals["autofixed"] += metric.Autofixed
		totals["warned"] += metric.Warned
		totals["blocked"] += metric.Blocked
	}

	var errorRate float64
	if totals["total"] > 0 {
		errorRate = float64(totals["blocked"]) / float64(totals["total"]) * 100.0
	}

	// Get current policy for context
	policy, err := s.store.GetContractPolicy(ctx, subscriptionID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to get contract policy"})
		return
	}

	report := types.ContractReport{
		Window:        window,
		Totals:        totals,
		ErrorRatePct:  errorRate,
		ActiveVersion: policy.ActiveSchemaVersion,
		Mode:          policy.Mode,
		TopFailures:   []types.ViolationSummary{}, // Could be populated with detailed failure analysis
	}

	c.JSON(http.StatusOK, report)
}