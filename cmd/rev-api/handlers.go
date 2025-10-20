package main

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/types"
)

func (s *Server) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"status": "ok",
		"service": "rev-api",
		"timestamp": time.Now().Unix(),
	})
}

func (s *Server) meterEvent(c *gin.Context) {
	var req types.MeterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	if req.TenantID == "" {
		req.TenantID = c.GetString("tenant_id")
	}
	
	if err := s.meter.Ingest(c.Request.Context(), req); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusAccepted, gin.H{"status": "accepted"})
}

func (s *Server) getUsage(c *gin.Context) {
	tenantID := c.GetString("tenant_id")
	
	req := types.UsageRequest{
		TenantID: tenantID,
	}
	
	if featureID := c.Query("feature_id"); featureID != "" {
		if id, err := uuid.Parse(featureID); err == nil {
			req.FeatureID = &id
		}
	}
	
	if metricID := c.Query("metric_id"); metricID != "" {
		if id, err := uuid.Parse(metricID); err == nil {
			req.MetricID = &id
		}
	}
	
	response, err := s.usage.GetUsage(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *Server) checkEntitlement(c *gin.Context) {
	var req types.EntitlementCheckRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	if req.TenantID == "" {
		req.TenantID = c.GetString("tenant_id")
	}
	
	response, err := s.entitlements.CheckEntitlement(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *Server) generateQuote(c *gin.Context) {
	var req types.QuoteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	if req.TenantID == "" {
		req.TenantID = c.GetString("tenant_id")
	}
	
	response, err := s.pricing.GenerateQuote(c.Request.Context(), req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, response)
}

func (s *Server) createInvoice(c *gin.Context) {
	type CreateInvoiceRequest struct {
		CustomerID uuid.UUID `json:"customer_id" binding:"required"`
	}
	
	var req CreateInvoiceRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	invoice, err := s.invoicing.GenerateInvoice(c.Request.Context(), req.CustomerID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusCreated, invoice)
}

func (s *Server) getInvoice(c *gin.Context) {
	invoiceID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid invoice ID"})
		return
	}
	
	invoice, err := s.getInvoiceByID(c.Request.Context(), invoiceID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "invoice not found"})
		return
	}
	
	c.JSON(http.StatusOK, invoice)
}

func (s *Server) finalizeInvoice(c *gin.Context) {
	invoiceID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid invoice ID"})
		return
	}
	
	if err := s.invoicing.FinalizeInvoice(c.Request.Context(), invoiceID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, gin.H{"status": "finalized"})
}

func (s *Server) createPayment(c *gin.Context) {
	type CreatePaymentRequest struct {
		InvoiceID uuid.UUID              `json:"invoice_id" binding:"required"`
		Gateway   types.PaymentGateway   `json:"gateway" binding:"required"`
	}
	
	var req CreatePaymentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	payment, err := s.payments.CreatePayment(c.Request.Context(), req.InvoiceID, req.Gateway)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusCreated, payment)
}

func (s *Server) handleWebhook(c *gin.Context) {
	gateway := types.PaymentGateway(c.Param("gateway"))
	
	if gateway != types.GatewayStripe && gateway != types.GatewayRazorpay {
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported gateway"})
		return
	}
	
	payload, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read payload"})
		return
	}
	
	signature := c.GetHeader("Stripe-Signature")
	if gateway == types.GatewayRazorpay {
		signature = c.GetHeader("X-Razorpay-Signature")
	}
	
	if err := s.payments.HandleWebhook(c.Request.Context(), gateway, payload, signature); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	
	c.JSON(http.StatusOK, gin.H{"status": "processed"})
}

func (s *Server) getInvoiceByID(ctx context.Context, invoiceID uuid.UUID) (*types.Invoice, error) {
	query := `
		SELECT id, customer_id, subscription_id, invoice_number, status, currency, subtotal, discount_amount, credit_applied, tax_amount, total, amount_due, amount_paid, billing_period_start, billing_period_end, due_date, paid_at, finalized_at, stripe_invoice_id, razorpay_invoice_id, line_items, created_at, updated_at
		FROM invoices
		WHERE id = $1`
	
	var invoice types.Invoice
	err := s.store.DB().QueryRow(ctx, query, invoiceID).Scan(
		&invoice.ID, &invoice.CustomerID, &invoice.SubscriptionID, &invoice.InvoiceNumber,
		&invoice.Status, &invoice.Currency, &invoice.Subtotal, &invoice.DiscountAmount,
		&invoice.CreditApplied, &invoice.TaxAmount, &invoice.Total, &invoice.AmountDue,
		&invoice.AmountPaid, &invoice.BillingPeriodStart, &invoice.BillingPeriodEnd,
		&invoice.DueDate, &invoice.PaidAt, &invoice.FinalizedAt, &invoice.StripeInvoiceID,
		&invoice.RazorpayInvoiceID, &invoice.LineItems, &invoice.CreatedAt, &invoice.UpdatedAt)
	
	if err != nil {
		return nil, err
	}
	
	return &invoice, nil
}

