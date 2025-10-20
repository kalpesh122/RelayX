package payments

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Service struct {
	store      *store.Store
	stripeGW   Gateway
	razorpayGW Gateway
}

type Gateway interface {
	CreatePayment(ctx context.Context, req CreatePaymentRequest) (*PaymentResult, error)
	GetPaymentStatus(ctx context.Context, gatewayPaymentID string) (*PaymentStatus, error)
	RefundPayment(ctx context.Context, gatewayPaymentID string, amount float64, reason string) (*RefundResult, error)
	HandleWebhook(ctx context.Context, payload []byte, signature string) (*WebhookEvent, error)
}

type CreatePaymentRequest struct {
	InvoiceID    uuid.UUID `json:"invoice_id"`
	CustomerID   uuid.UUID `json:"customer_id"`
	Amount       float64   `json:"amount"`
	Currency     string    `json:"currency"`
	Description  string    `json:"description"`
	ReturnURL    string    `json:"return_url,omitempty"`
	CancelURL    string    `json:"cancel_url,omitempty"`
	Metadata     map[string]interface{} `json:"metadata,omitempty"`
}

type PaymentResult struct {
	GatewayPaymentID string  `json:"gateway_payment_id"`
	Status           string  `json:"status"`
	PaymentURL       *string `json:"payment_url,omitempty"`
	Fee              float64 `json:"fee"`
	NetAmount        float64 `json:"net_amount"`
}

type PaymentStatus struct {
	Status        string    `json:"status"`
	FailureReason *string   `json:"failure_reason,omitempty"`
	ProcessedAt   *time.Time `json:"processed_at,omitempty"`
	Fee           float64    `json:"fee"`
	NetAmount     float64    `json:"net_amount"`
}

type RefundResult struct {
	RefundID string  `json:"refund_id"`
	Amount   float64 `json:"amount"`
	Status   string  `json:"status"`
}

type WebhookEvent struct {
	Type             string                 `json:"type"`
	GatewayPaymentID string                 `json:"gateway_payment_id"`
	Status           string                 `json:"status"`
	FailureReason    *string                `json:"failure_reason,omitempty"`
	ProcessedAt      *time.Time             `json:"processed_at,omitempty"`
	Fee              float64                `json:"fee"`
	NetAmount        float64                `json:"net_amount"`
	Metadata         map[string]interface{} `json:"metadata,omitempty"`
}

func New(store *store.Store, stripeGW, razorpayGW Gateway) *Service {
	return &Service{
		store:      store,
		stripeGW:   stripeGW,
		razorpayGW: razorpayGW,
	}
}

func (s *Service) CreatePayment(ctx context.Context, invoiceID uuid.UUID, gateway types.PaymentGateway) (*types.Payment, error) {
	invoice, err := s.getInvoice(ctx, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("failed to get invoice: %w", err)
	}
	
	if invoice.AmountDue <= 0 {
		return nil, fmt.Errorf("invoice has no amount due")
	}
	
	customer, err := s.getCustomer(ctx, invoice.CustomerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	
	payment := &types.Payment{
		ID:         uuid.New(),
		InvoiceID:  invoiceID,
		CustomerID: invoice.CustomerID,
		Gateway:    gateway,
		Amount:     invoice.AmountDue,
		Currency:   invoice.Currency,
		Status:     types.PaymentPending,
		Metadata:   types.JSONB{
			"invoice_number": invoice.InvoiceNumber,
			"tenant_id":      customer.TenantID,
		},
	}
	
	if err := s.store.CreatePayment(ctx, payment); err != nil {
		return nil, fmt.Errorf("failed to create payment record: %w", err)
	}
	
	var gw Gateway
	switch gateway {
	case types.GatewayStripe:
		gw = s.stripeGW
	case types.GatewayRazorpay:
		gw = s.razorpayGW
	default:
		return nil, fmt.Errorf("unsupported gateway: %s", gateway)
	}
	
	req := CreatePaymentRequest{
		InvoiceID:   invoiceID,
		CustomerID:  invoice.CustomerID,
		Amount:      invoice.AmountDue,
		Currency:    invoice.Currency,
		Description: fmt.Sprintf("Payment for invoice %s", invoice.InvoiceNumber),
		Metadata: map[string]interface{}{
			"payment_id":     payment.ID.String(),
			"invoice_id":     invoiceID.String(),
			"customer_id":    invoice.CustomerID.String(),
			"tenant_id":      customer.TenantID,
		},
	}
	
	result, err := gw.CreatePayment(ctx, req)
	if err != nil {
		s.store.UpdatePaymentStatus(ctx, payment.ID, types.PaymentFailed, nil, &err.Error(), nil)
		return nil, fmt.Errorf("failed to create payment with gateway: %w", err)
	}
	
	payment.GatewayPaymentID = &result.GatewayPaymentID
	payment.Status = types.PaymentStatus(result.Status)
	payment.GatewayFee = result.Fee
	payment.NetAmount = &result.NetAmount
	
	if err := s.store.UpdatePaymentStatus(ctx, payment.ID, payment.Status, payment.GatewayPaymentID, nil, nil); err != nil {
		return nil, fmt.Errorf("failed to update payment status: %w", err)
	}
	
	return payment, nil
}

func (s *Service) HandleWebhook(ctx context.Context, gateway types.PaymentGateway, payload []byte, signature string) error {
	var gw Gateway
	switch gateway {
	case types.GatewayStripe:
		gw = s.stripeGW
	case types.GatewayRazorpay:
		gw = s.razorpayGW
	default:
		return fmt.Errorf("unsupported gateway: %s", gateway)
	}
	
	event, err := gw.HandleWebhook(ctx, payload, signature)
	if err != nil {
		return fmt.Errorf("failed to process webhook: %w", err)
	}
	
	return s.processWebhookEvent(ctx, event)
}

func (s *Service) processWebhookEvent(ctx context.Context, event *WebhookEvent) error {
	payment, err := s.getPaymentByGatewayID(ctx, event.GatewayPaymentID)
	if err != nil {
		return fmt.Errorf("failed to get payment: %w", err)
	}
	if payment == nil {
		return fmt.Errorf("payment not found for gateway ID: %s", event.GatewayPaymentID)
	}
	
	status := types.PaymentStatus(event.Status)
	
	err = s.store.UpdatePaymentStatus(ctx, payment.ID, status, &event.GatewayPaymentID, event.FailureReason, event.ProcessedAt)
	if err != nil {
		return fmt.Errorf("failed to update payment status: %w", err)
	}
	
	if status == types.PaymentSucceeded {
		err = s.store.UpdateInvoiceStatus(ctx, payment.InvoiceID, types.InvoicePaid, event.ProcessedAt, payment.Amount)
		if err != nil {
			return fmt.Errorf("failed to update invoice status: %w", err)
		}
	}
	
	return nil
}

func (s *Service) RefundPayment(ctx context.Context, paymentID uuid.UUID, amount float64, reason string) error {
	payment, err := s.getPayment(ctx, paymentID)
	if err != nil {
		return fmt.Errorf("failed to get payment: %w", err)
	}
	
	if payment.Status != types.PaymentSucceeded {
		return fmt.Errorf("cannot refund payment with status: %s", payment.Status)
	}
	
	if payment.GatewayPaymentID == nil {
		return fmt.Errorf("payment has no gateway payment ID")
	}
	
	var gw Gateway
	switch payment.Gateway {
	case types.GatewayStripe:
		gw = s.stripeGW
	case types.GatewayRazorpay:
		gw = s.razorpayGW
	default:
		return fmt.Errorf("unsupported gateway: %s", payment.Gateway)
	}
	
	_, err = gw.RefundPayment(ctx, *payment.GatewayPaymentID, amount, reason)
	if err != nil {
		return fmt.Errorf("failed to refund payment: %w", err)
	}
	
	now := time.Now()
	payment.RefundedAt = &now
	payment.RefundReason = &reason
	payment.Status = types.PaymentRefunded
	
	return s.store.UpdatePaymentStatus(ctx, payment.ID, payment.Status, payment.GatewayPaymentID, payment.FailureReason, &now)
}

func (s *Service) getInvoice(ctx context.Context, invoiceID uuid.UUID) (*types.Invoice, error) {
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

func (s *Service) getPayment(ctx context.Context, paymentID uuid.UUID) (*types.Payment, error) {
	query := `
		SELECT id, invoice_id, customer_id, gateway, gateway_payment_id, amount, currency, status, failure_reason, gateway_fee, net_amount, processed_at, refunded_at, refund_reason, metadata, created_at, updated_at
		FROM payments
		WHERE id = $1`
	
	var payment types.Payment
	err := s.store.DB().QueryRow(ctx, query, paymentID).Scan(
		&payment.ID, &payment.InvoiceID, &payment.CustomerID, &payment.Gateway,
		&payment.GatewayPaymentID, &payment.Amount, &payment.Currency, &payment.Status,
		&payment.FailureReason, &payment.GatewayFee, &payment.NetAmount, &payment.ProcessedAt,
		&payment.RefundedAt, &payment.RefundReason, &payment.Metadata, &payment.CreatedAt, &payment.UpdatedAt)
	
	if err != nil {
		return nil, err
	}
	
	return &payment, nil
}

func (s *Service) getPaymentByGatewayID(ctx context.Context, gatewayPaymentID string) (*types.Payment, error) {
	query := `
		SELECT id, invoice_id, customer_id, gateway, gateway_payment_id, amount, currency, status, failure_reason, gateway_fee, net_amount, processed_at, refunded_at, refund_reason, metadata, created_at, updated_at
		FROM payments
		WHERE gateway_payment_id = $1`
	
	var payment types.Payment
	err := s.store.DB().QueryRow(ctx, query, gatewayPaymentID).Scan(
		&payment.ID, &payment.InvoiceID, &payment.CustomerID, &payment.Gateway,
		&payment.GatewayPaymentID, &payment.Amount, &payment.Currency, &payment.Status,
		&payment.FailureReason, &payment.GatewayFee, &payment.NetAmount, &payment.ProcessedAt,
		&payment.RefundedAt, &payment.RefundReason, &payment.Metadata, &payment.CreatedAt, &payment.UpdatedAt)
	
	if err != nil {
		return nil, err
	}
	
	return &payment, nil
}