package main

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"

	"github.com/relayx/backend/pkg/types"
)

func (s *Server) lookupIdentity(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.MustGet("tenant_id").(string)

	var req types.LookupRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !types.ValidateIdentityKind(req.Identity.Kind) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid identity kind"})
		return
	}

	token, err := s.tokenizer.MaybeTokenize(tenantID, req.Identity.Kind, req.Identity.Value)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tokenization failed"})
		return
	}

	vendors, err := s.store.QueryByToken(ctx, tenantID, req.Identity.Kind, token, req.Since, req.Until)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "lineage query failed"})
		return
	}

	var vendorLineage []types.VendorLineage
	for _, vendor := range vendors {
		vendorLineage = append(vendorLineage, types.VendorLineage{
			VendorID:  vendor.VendorID,
			Name:      vendor.Name,
			Count:     vendor.Count,
			FirstSeen: vendor.FirstSeen,
			LastSeen:  vendor.LastSeen,
			Paths:     vendor.Paths,
		})
	}

	response := types.LookupResponse{
		Vendors: vendorLineage,
	}

	c.JSON(http.StatusOK, response)
}

func (s *Server) fieldMap(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.MustGet("tenant_id").(string)

	var req types.FieldMapRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	result, err := s.store.FieldMap(ctx, tenantID, req.Path, req.Since, req.Until)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "field map query failed"})
		return
	}

	var vendors []types.VendorUsage
	for _, v := range result.Vendors {
		vendors = append(vendors, types.VendorUsage{
			VendorID: v.VendorID,
			Count:    v.Count,
		})
	}

	var subscriptions []types.SubscriptionUsage
	for _, s := range result.Subscriptions {
		subscriptions = append(subscriptions, types.SubscriptionUsage{
			SubscriptionID: s.SubscriptionID,
			Count:          s.Count,
		})
	}

	response := types.FieldMapResponse{
		Vendors:       vendors,
		Subscriptions: subscriptions,
	}

	c.JSON(http.StatusOK, response)
}

func (s *Server) createCampaign(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.MustGet("tenant_id").(string)

	var req types.CreateCampaignRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !types.ValidateIdentityKind(req.Identity.Kind) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid identity kind"})
		return
	}

	token, err := s.tokenizer.MaybeTokenize(tenantID, req.Identity.Kind, req.Identity.Value)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "tokenization failed"})
		return
	}

	if req.DryRun {
		vendors, err := s.store.ResolveVendors(ctx, tenantID, token, req.Since, req.Until)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "vendor resolution failed"})
			return
		}

		var estimates []types.VendorEstimate
		for _, vendorID := range vendors {
			estimates = append(estimates, types.VendorEstimate{
				VendorID:      vendorID,
				EstimateCount: 1,
			})
		}

		response := types.CreateCampaignResponse{
			CampaignID: "dry-run",
			Vendors:    estimates,
		}

		c.JSON(http.StatusOK, response)
		return
	}

	campaign, estimates, err := s.orchestrator.StartCampaign(ctx, tenantID, req.Identity.Kind, token, req.Since, req.Until, "api")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "campaign creation failed"})
		return
	}

	var vendorEstimates []types.VendorEstimate
	for _, est := range estimates {
		vendorEstimates = append(vendorEstimates, types.VendorEstimate{
			VendorID:      est.VendorID,
			EstimateCount: est.EstimateCount,
		})
	}

	response := types.CreateCampaignResponse{
		CampaignID: campaign.ID,
		Vendors:    vendorEstimates,
	}

	c.JSON(http.StatusCreated, response)
}

func (s *Server) getCampaign(c *gin.Context) {
	ctx := c.Request.Context()
	campaignID := c.Param("id")

	campaign, err := s.orchestrator.GetCampaign(ctx, campaignID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "campaign not found"})
		return
	}

	var tasks []types.TaskInfo
	for _, task := range campaign.Tasks {
		tasks = append(tasks, types.TaskInfo{
			VendorID:   task.VendorID,
			Status:     task.Status,
			LastUpdate: task.UpdatedAt,
			ReceiptRef: task.ReceiptRef,
		})
	}

	response := types.CampaignStatusResponse{
		ID:          campaign.ID,
		Status:      campaign.Status,
		CreatedAt:   campaign.CreatedAt,
		CompletedAt: campaign.CompletedAt,
		Tasks:       tasks,
	}

	c.JSON(http.StatusOK, response)
}

func (s *Server) cancelCampaign(c *gin.Context) {
	ctx := c.Request.Context()
	campaignID := c.Param("id")

	if err := s.orchestrator.CancelCampaign(ctx, campaignID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "campaign cancellation failed"})
		return
	}

	c.JSON(http.StatusOK, types.StatusResponse{Status: "canceled"})
}

func (s *Server) retryTask(c *gin.Context) {
	ctx := c.Request.Context()
	taskIDStr := c.Param("task_id")

	taskID, err := strconv.ParseInt(taskIDStr, 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid task ID"})
		return
	}

	if err := s.orchestrator.UpdateTaskStatus(ctx, taskID, "pending", nil, nil); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "task retry failed"})
		return
	}

	c.JSON(http.StatusOK, types.StatusResponse{Status: "retrying"})
}

func (s *Server) createVendor(c *gin.Context) {
	ctx := c.Request.Context()

	var req types.CreateVendorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !types.ValidateConnectorType(req.ErasureAPIKind) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid erasure API kind"})
		return
	}

	vendor := &vendors.Vendor{
		VendorID:       req.VendorID,
		Name:           req.Name,
		ErasureAPIKind: req.ErasureAPIKind,
		AuthConfig:     req.AuthConfig,
	}

	if err := s.registry.CreateVendor(ctx, vendor); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "vendor creation failed"})
		return
	}

	response := types.VendorResponse{
		VendorID:       vendor.VendorID,
		Name:           vendor.Name,
		ErasureAPIKind: vendor.ErasureAPIKind,
		AuthConfig:     vendor.AuthConfig,
		CreatedAt:      vendor.CreatedAt,
		UpdatedAt:      vendor.UpdatedAt,
	}

	c.JSON(http.StatusCreated, response)
}

func (s *Server) updateVendor(c *gin.Context) {
	ctx := c.Request.Context()
	vendorID := c.Param("vendor_id")

	var req types.CreateVendorRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !types.ValidateConnectorType(req.ErasureAPIKind) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid erasure API kind"})
		return
	}

	vendor := &vendors.Vendor{
		VendorID:       vendorID,
		Name:           req.Name,
		ErasureAPIKind: req.ErasureAPIKind,
		AuthConfig:     req.AuthConfig,
	}

	if err := s.registry.UpdateVendor(ctx, vendor); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "vendor update failed"})
		return
	}

	response := types.VendorResponse{
		VendorID:       vendor.VendorID,
		Name:           vendor.Name,
		ErasureAPIKind: vendor.ErasureAPIKind,
		AuthConfig:     vendor.AuthConfig,
		CreatedAt:      vendor.CreatedAt,
		UpdatedAt:      vendor.UpdatedAt,
	}

	c.JSON(http.StatusOK, response)
}

func (s *Server) getVendor(c *gin.Context) {
	ctx := c.Request.Context()
	vendorID := c.Param("vendor_id")

	vendor, err := s.registry.GetVendor(ctx, vendorID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "vendor not found"})
		return
	}

	response := types.VendorResponse{
		VendorID:       vendor.VendorID,
		Name:           vendor.Name,
		ErasureAPIKind: vendor.ErasureAPIKind,
		AuthConfig:     vendor.AuthConfig,
		CreatedAt:      vendor.CreatedAt,
		UpdatedAt:      vendor.UpdatedAt,
	}

	c.JSON(http.StatusOK, response)
}

func (s *Server) listVendors(c *gin.Context) {
	ctx := c.Request.Context()

	vendorList, err := s.registry.ListVendors(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "vendor listing failed"})
		return
	}

	var vendors []types.VendorResponse
	for _, vendor := range vendorList {
		vendors = append(vendors, types.VendorResponse{
			VendorID:       vendor.VendorID,
			Name:           vendor.Name,
			ErasureAPIKind: vendor.ErasureAPIKind,
			AuthConfig:     vendor.AuthConfig,
			CreatedAt:      vendor.CreatedAt,
			UpdatedAt:      vendor.UpdatedAt,
		})
	}

	c.JSON(http.StatusOK, gin.H{"vendors": vendors})
}

func (s *Server) createEndpointMapping(c *gin.Context) {
	ctx := c.Request.Context()

	var req types.CreateEndpointMappingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := s.registry.CreateEndpointMapping(ctx, req.EndpointID, req.VendorID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "endpoint mapping creation failed"})
		return
	}

	c.JSON(http.StatusCreated, types.StatusResponse{Status: "created"})
}

func (s *Server) updateRetentionPolicy(c *gin.Context) {
	ctx := c.Request.Context()
	tenantID := c.MustGet("tenant_id").(string)

	var req types.RetentionPolicyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if !types.ValidateRetentionAction(req.Action) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid retention action"})
		return
	}

	query := `
		INSERT INTO trace_retention (tenant_id, path, keep_days, action)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, path)
		DO UPDATE SET keep_days = $3, action = $4`

	_, err := s.db.Exec(ctx, query, tenantID, req.Path, req.KeepDays, req.Action)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "retention policy update failed"})
		return
	}

	c.JSON(http.StatusOK, types.StatusResponse{Status: "updated"})
}