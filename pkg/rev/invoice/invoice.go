package invoice

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
	"github.com/RelayX/Backend/pkg/rev/price"
)

type Service struct {
	store *store.Store
	pricing *price.Engine
}

func New(store *store.Store, pricing *price.Engine) *Service {
	return &Service{
		store: store,
		pricing: pricing,
	}
}

func (s *Service) GenerateInvoice(ctx context.Context, customerID uuid.UUID) (*types.Invoice, error) {
	customer, err := s.getCustomer(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return nil, fmt.Errorf("no active subscription for customer %s", customerID)
	}
	
	billingPeriod := types.BillingPeriod{
		Start: subscription.CurrentPeriodStart,
		End:   subscription.CurrentPeriodEnd,
	}
	
	quote, err := s.pricing.GenerateQuote(ctx, types.QuoteRequest{
		TenantID:      customer.TenantID,
		PlanID:        &subscription.PlanID,
		BillingPeriod: &billingPeriod,
		ApplyCredits:  true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to generate quote: %w", err)
	}
	
	invoiceNumber := s.generateInvoiceNumber(customer.TenantID)
	
	lineItemsJSON := s.convertLineItems(quote.LineItems)
	
	invoice := &types.Invoice{
		ID:                 uuid.New(),
		CustomerID:         customerID,
		SubscriptionID:     subscription.ID,
		InvoiceNumber:      invoiceNumber,
		Status:             types.InvoiceDraft,
		Currency:           quote.Currency,
		Subtotal:           quote.Subtotal,
		DiscountAmount:     quote.DiscountAmount,
		CreditApplied:      quote.CreditApplied,
		TaxAmount:          quote.TaxAmount,
		Total:              quote.Total,
		AmountDue:          quote.Total,
		AmountPaid:         0,
		BillingPeriodStart: billingPeriod.Start,
		BillingPeriodEnd:   billingPeriod.End,
		DueDate:            time.Now().AddDate(0, 0, 30),
		LineItems:          lineItemsJSON,
	}
	
	if err := s.store.CreateInvoice(ctx, invoice); err != nil {
		return nil, fmt.Errorf("failed to create invoice: %w", err)
	}
	
	if quote.CreditApplied > 0 {
		if err := s.store.ApplyCredits(ctx, customerID, quote.CreditApplied); err != nil {
			return nil, fmt.Errorf("failed to apply credits: %w", err)
		}
	}
	
	return invoice, nil
}

func (s *Service) FinalizeInvoice(ctx context.Context, invoiceID uuid.UUID) error {
	now := time.Now()
	return s.store.UpdateInvoiceStatus(ctx, invoiceID, types.InvoiceOpen, nil, 0)
}

func (s *Service) MarkInvoicePaid(ctx context.Context, invoiceID uuid.UUID, amountPaid float64) error {
	now := time.Now()
	return s.store.UpdateInvoiceStatus(ctx, invoiceID, types.InvoicePaid, &now, amountPaid)
}

func (s *Service) VoidInvoice(ctx context.Context, invoiceID uuid.UUID) error {
	return s.store.UpdateInvoiceStatus(ctx, invoiceID, types.InvoiceVoid, nil, 0)
}

func (s *Service) generateInvoiceNumber(tenantID string) string {
	timestamp := time.Now().Format("20060102")
	return fmt.Sprintf("INV-%s-%s-%d", tenantID, timestamp, time.Now().Unix()%10000)
}

func (s *Service) convertLineItems(quoteItems []types.QuoteLineItem) types.JSONB {
	items := make([]map[string]interface{}, len(quoteItems))
	
	for i, item := range quoteItems {
		items[i] = map[string]interface{}{
			"feature_id":     item.FeatureID,
			"feature_name":   item.FeatureName,
			"metric_id":      item.MetricID,
			"metric_name":    item.MetricName,
			"quantity":       item.Quantity,
			"unit_price":     item.UnitPrice,
			"amount":         item.Amount,
			"tier_breakdown": item.TierBreakdown,
		}
	}
	
	return types.JSONB{"items": items}
}

func (s *Service) getCustomer(ctx context.Context, customerID uuid.UUID) (*types.Customer, error) {
	query := `
		SELECT id, tenant_id, name, email, billing_email, payment_method_id, stripe_customer_id, razorpay_customer_id, status, created_at, updated_at
		FROM customers
		WHERE id = $1`
	
	var customer types.Customer
	
	err := s.store.DB().QueryRow(ctx, query, customerID).Scan(
		&customer.ID, &customer.TenantID, &customer.Name, &customer.Email,
		&customer.BillingEmail, &customer.PaymentMethodID, &customer.StripeCustomerID,
		&customer.RazorpayCustomerID, &customer.Status, &customer.CreatedAt, &customer.UpdatedAt)
	
	if err != nil {
		return nil, err
	}
	
	return &customer, nil
}