package dunning

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
	"github.com/RelayX/Backend/pkg/rev/payments"
)

type Service struct {
	store    *store.Store
	payments *payments.Service
}

type DunningConfig struct {
	MaxRetries      int           `json:"max_retries"`
	RetryIntervals  []time.Duration `json:"retry_intervals"`
	SuspendAfter    time.Duration `json:"suspend_after"`
	CancelAfter     time.Duration `json:"cancel_after"`
}

type DunningAttempt struct {
	ID          uuid.UUID `json:"id"`
	InvoiceID   uuid.UUID `json:"invoice_id"`
	CustomerID  uuid.UUID `json:"customer_id"`
	AttemptNum  int       `json:"attempt_num"`
	Status      string    `json:"status"`
	FailureReason *string `json:"failure_reason,omitempty"`
	NextAttempt *time.Time `json:"next_attempt,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

func New(store *store.Store, payments *payments.Service) *Service {
	return &Service{
		store:    store,
		payments: payments,
	}
}

func (s *Service) GetDefaultConfig() DunningConfig {
	return DunningConfig{
		MaxRetries: 3,
		RetryIntervals: []time.Duration{
			24 * time.Hour,  // Retry after 1 day
			72 * time.Hour,  // Retry after 3 days
			168 * time.Hour, // Retry after 7 days
		},
		SuspendAfter: 14 * 24 * time.Hour, // Suspend after 14 days
		CancelAfter:  30 * 24 * time.Hour, // Cancel after 30 days
	}
}

func (s *Service) ProcessFailedPayments(ctx context.Context, config DunningConfig) error {
	failedInvoices, err := s.getFailedInvoices(ctx)
	if err != nil {
		return fmt.Errorf("failed to get failed invoices: %w", err)
	}
	
	for _, invoice := range failedInvoices {
		if err := s.processFailedInvoice(ctx, invoice, config); err != nil {
			return fmt.Errorf("failed to process invoice %s: %w", invoice.ID, err)
		}
	}
	
	return nil
}

func (s *Service) processFailedInvoice(ctx context.Context, invoice types.Invoice, config DunningConfig) error {
	attempts, err := s.getDunningAttempts(ctx, invoice.ID)
	if err != nil {
		return fmt.Errorf("failed to get dunning attempts: %w", err)
	}
	
	attemptCount := len(attempts)
	
	if attemptCount >= config.MaxRetries {
		return s.handleMaxRetriesReached(ctx, invoice, config)
	}
	
	lastAttempt := s.getLastAttempt(attempts)
	if lastAttempt != nil && lastAttempt.NextAttempt != nil && time.Now().Before(*lastAttempt.NextAttempt) {
		return nil
	}
	
	return s.retryPayment(ctx, invoice, attemptCount, config)
}

func (s *Service) retryPayment(ctx context.Context, invoice types.Invoice, attemptNum int, config DunningConfig) error {
	customer, err := s.getCustomer(ctx, invoice.CustomerID)
	if err != nil {
		return fmt.Errorf("failed to get customer: %w", err)
	}
	
	gateway := s.selectPaymentGateway(customer)
	
	payment, err := s.payments.CreatePayment(ctx, invoice.ID, gateway)
	if err != nil {
		nextAttempt := s.calculateNextAttempt(attemptNum, config)
		
		attempt := &DunningAttempt{
			ID:            uuid.New(),
			InvoiceID:     invoice.ID,
			CustomerID:    invoice.CustomerID,
			AttemptNum:    attemptNum + 1,
			Status:        "failed",
			FailureReason: &err.Error(),
			NextAttempt:   nextAttempt,
			CreatedAt:     time.Now(),
		}
		
		if err := s.createDunningAttempt(ctx, attempt); err != nil {
			return fmt.Errorf("failed to create dunning attempt: %w", err)
		}
		
		return fmt.Errorf("payment retry failed: %w", err)
	}
	
	attempt := &DunningAttempt{
		ID:         uuid.New(),
		InvoiceID:  invoice.ID,
		CustomerID: invoice.CustomerID,
		AttemptNum: attemptNum + 1,
		Status:     string(payment.Status),
		CreatedAt:  time.Now(),
	}
	
	return s.createDunningAttempt(ctx, attempt)
}

func (s *Service) handleMaxRetriesReached(ctx context.Context, invoice types.Invoice, config DunningConfig) error {
	daysSinceCreation := time.Since(invoice.CreatedAt)
	
	if daysSinceCreation >= config.CancelAfter {
		return s.cancelSubscription(ctx, invoice.CustomerID, "Payment failed after maximum retries")
	}
	
	if daysSinceCreation >= config.SuspendAfter {
		return s.suspendSubscription(ctx, invoice.CustomerID, "Payment failed - account suspended")
	}
	
	return nil
}

func (s *Service) cancelSubscription(ctx context.Context, customerID uuid.UUID, reason string) error {
	query := `
		UPDATE subscriptions 
		SET status = 'cancelled', cancelled_at = now(), updated_at = now()
		WHERE customer_id = $1 AND status NOT IN ('cancelled', 'unpaid')`
	
	_, err := s.store.DB().Exec(ctx, query, customerID)
	if err != nil {
		return fmt.Errorf("failed to cancel subscription: %w", err)
	}
	
	return s.updateCustomerStatus(ctx, customerID, "cancelled")
}

func (s *Service) suspendSubscription(ctx context.Context, customerID uuid.UUID, reason string) error {
	query := `
		UPDATE subscriptions 
		SET status = 'past_due', updated_at = now()
		WHERE customer_id = $1 AND status = 'active'`
	
	_, err := s.store.DB().Exec(ctx, query, customerID)
	if err != nil {
		return fmt.Errorf("failed to suspend subscription: %w", err)
	}
	
	return s.updateCustomerStatus(ctx, customerID, "suspended")
}

func (s *Service) updateCustomerStatus(ctx context.Context, customerID uuid.UUID, status string) error {
	query := `
		UPDATE customers 
		SET status = $2, updated_at = now()
		WHERE id = $1`
	
	_, err := s.store.DB().Exec(ctx, query, customerID, status)
	return err
}

func (s *Service) calculateNextAttempt(attemptNum int, config DunningConfig) *time.Time {
	if attemptNum >= len(config.RetryIntervals) {
		return nil
	}
	
	nextAttempt := time.Now().Add(config.RetryIntervals[attemptNum])
	return &nextAttempt
}

func (s *Service) selectPaymentGateway(customer *types.Customer) types.PaymentGateway {
	if customer.StripeCustomerID != nil {
		return types.GatewayStripe
	}
	if customer.RazorpayCustomerID != nil {
		return types.GatewayRazorpay
	}
	
	return types.GatewayStripe
}

func (s *Service) getFailedInvoices(ctx context.Context) ([]types.Invoice, error) {
	query := `
		SELECT id, customer_id, subscription_id, invoice_number, status, currency, subtotal, discount_amount, credit_applied, tax_amount, total, amount_due, amount_paid, billing_period_start, billing_period_end, due_date, paid_at, finalized_at, stripe_invoice_id, razorpay_invoice_id, line_items, created_at, updated_at
		FROM invoices
		WHERE status = 'open' AND due_date < now() AND amount_due > 0
		ORDER BY due_date ASC`
	
	rows, err := s.store.DB().Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var invoices []types.Invoice
	for rows.Next() {
		var invoice types.Invoice
		err := rows.Scan(
			&invoice.ID, &invoice.CustomerID, &invoice.SubscriptionID, &invoice.InvoiceNumber,
			&invoice.Status, &invoice.Currency, &invoice.Subtotal, &invoice.DiscountAmount,
			&invoice.CreditApplied, &invoice.TaxAmount, &invoice.Total, &invoice.AmountDue,
			&invoice.AmountPaid, &invoice.BillingPeriodStart, &invoice.BillingPeriodEnd,
			&invoice.DueDate, &invoice.PaidAt, &invoice.FinalizedAt, &invoice.StripeInvoiceID,
			&invoice.RazorpayInvoiceID, &invoice.LineItems, &invoice.CreatedAt, &invoice.UpdatedAt)
		if err != nil {
			return nil, err
		}
		invoices = append(invoices, invoice)
	}
	
	return invoices, rows.Err()
}

func (s *Service) getDunningAttempts(ctx context.Context, invoiceID uuid.UUID) ([]DunningAttempt, error) {
	query := `
		SELECT id, invoice_id, customer_id, attempt_num, status, failure_reason, next_attempt, created_at, updated_at
		FROM dunning_attempts
		WHERE invoice_id = $1
		ORDER BY attempt_num ASC`
	
	rows, err := s.store.DB().Query(ctx, query, invoiceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var attempts []DunningAttempt
	for rows.Next() {
		var attempt DunningAttempt
		err := rows.Scan(
			&attempt.ID, &attempt.InvoiceID, &attempt.CustomerID, &attempt.AttemptNum,
			&attempt.Status, &attempt.FailureReason, &attempt.NextAttempt,
			&attempt.CreatedAt, &attempt.UpdatedAt)
		if err != nil {
			return nil, err
		}
		attempts = append(attempts, attempt)
	}
	
	return attempts, rows.Err()
}

func (s *Service) getLastAttempt(attempts []DunningAttempt) *DunningAttempt {
	if len(attempts) == 0 {
		return nil
	}
	return &attempts[len(attempts)-1]
}

func (s *Service) createDunningAttempt(ctx context.Context, attempt *DunningAttempt) error {
	query := `
		INSERT INTO dunning_attempts (id, invoice_id, customer_id, attempt_num, status, failure_reason, next_attempt)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`
	
	_, err := s.store.DB().Exec(ctx, query,
		attempt.ID, attempt.InvoiceID, attempt.CustomerID, attempt.AttemptNum,
		attempt.Status, attempt.FailureReason, attempt.NextAttempt)
	
	return err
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