package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Store struct {
	db *pgxpool.Pool
}

func (s *Store) DB() *pgxpool.Pool {
	return s.db
}

func New(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

func (s *Store) CreateMeteringEvent(ctx context.Context, event *types.MeteringEvent) error {
	query := `
		INSERT INTO metering_events (tenant_id, customer_id, feature_id, metric_id, event_id, value, metadata, occurred_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (tenant_id, event_id) DO NOTHING`
	
	_, err := s.db.Exec(ctx, query,
		event.TenantID, event.CustomerID, event.FeatureID, event.MetricID,
		event.EventID, event.Value, event.Metadata, event.OccurredAt)
	return err
}

func (s *Store) GetUnprocessedMeteringEvents(ctx context.Context, limit int) ([]types.MeteringEvent, error) {
	query := `
		SELECT id, tenant_id, customer_id, feature_id, metric_id, event_id, value, metadata, occurred_at, ingested_at, processed
		FROM metering_events
		WHERE NOT processed
		ORDER BY ingested_at ASC
		LIMIT $1`
	
	rows, err := s.db.Query(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var events []types.MeteringEvent
	for rows.Next() {
		var event types.MeteringEvent
		err := rows.Scan(
			&event.ID, &event.TenantID, &event.CustomerID, &event.FeatureID,
			&event.MetricID, &event.EventID, &event.Value, &event.Metadata,
			&event.OccurredAt, &event.IngestedAt, &event.Processed)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Store) MarkMeteringEventsProcessed(ctx context.Context, eventIDs []uuid.UUID) error {
	query := `UPDATE metering_events SET processed = true WHERE id = ANY($1)`
	_, err := s.db.Exec(ctx, query, eventIDs)
	return err
}

func (s *Store) CreateUsageSnapshot(ctx context.Context, snapshot *types.UsageSnapshot) error {
	query := `
		INSERT INTO usage_snapshots (subscription_id, feature_id, metric_id, period_start, period_end, usage_value, billable_value, tier_breakdown)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (subscription_id, feature_id, metric_id, period_start)
		DO UPDATE SET usage_value = EXCLUDED.usage_value, billable_value = EXCLUDED.billable_value, tier_breakdown = EXCLUDED.tier_breakdown, updated_at = now()`
	
	_, err := s.db.Exec(ctx, query,
		snapshot.SubscriptionID, snapshot.FeatureID, snapshot.MetricID,
		snapshot.PeriodStart, snapshot.PeriodEnd, snapshot.UsageValue,
		snapshot.BillableValue, snapshot.TierBreakdown)
	return err
}

func (s *Store) GetUsageSnapshots(ctx context.Context, subscriptionID uuid.UUID, periodStart, periodEnd time.Time) ([]types.UsageSnapshot, error) {
	query := `
		SELECT id, subscription_id, feature_id, metric_id, period_start, period_end, usage_value, billable_value, tier_breakdown, created_at, updated_at
		FROM usage_snapshots
		WHERE subscription_id = $1 AND period_start >= $2 AND period_end <= $3
		ORDER BY feature_id, metric_id`
	
	rows, err := s.db.Query(ctx, query, subscriptionID, periodStart, periodEnd)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var snapshots []types.UsageSnapshot
	for rows.Next() {
		var snapshot types.UsageSnapshot
		err := rows.Scan(
			&snapshot.ID, &snapshot.SubscriptionID, &snapshot.FeatureID,
			&snapshot.MetricID, &snapshot.PeriodStart, &snapshot.PeriodEnd,
			&snapshot.UsageValue, &snapshot.BillableValue, &snapshot.TierBreakdown,
			&snapshot.CreatedAt, &snapshot.UpdatedAt)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}
	return snapshots, rows.Err()
}

func (s *Store) GetCustomerByTenant(ctx context.Context, tenantID string) (*types.Customer, error) {
	query := `
		SELECT id, tenant_id, name, email, billing_email, payment_method_id, stripe_customer_id, razorpay_customer_id, status, created_at, updated_at
		FROM customers
		WHERE tenant_id = $1`
	
	var customer types.Customer
	err := s.db.QueryRow(ctx, query, tenantID).Scan(
		&customer.ID, &customer.TenantID, &customer.Name, &customer.Email,
		&customer.BillingEmail, &customer.PaymentMethodID, &customer.StripeCustomerID,
		&customer.RazorpayCustomerID, &customer.Status, &customer.CreatedAt, &customer.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &customer, nil
}

func (s *Store) CreateCustomer(ctx context.Context, customer *types.Customer) error {
	query := `
		INSERT INTO customers (id, tenant_id, name, email, billing_email, payment_method_id, stripe_customer_id, razorpay_customer_id, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`
	
	_, err := s.db.Exec(ctx, query,
		customer.ID, customer.TenantID, customer.Name, customer.Email,
		customer.BillingEmail, customer.PaymentMethodID, customer.StripeCustomerID,
		customer.RazorpayCustomerID, customer.Status)
	return err
}

func (s *Store) GetActiveSubscription(ctx context.Context, customerID uuid.UUID) (*types.Subscription, error) {
	query := `
		SELECT id, customer_id, plan_id, status, trial_start, trial_end, current_period_start, current_period_end, cancel_at_period_end, cancelled_at, stripe_subscription_id, razorpay_subscription_id, created_at, updated_at
		FROM subscriptions
		WHERE customer_id = $1 AND status IN ('active', 'trialing')
		ORDER BY created_at DESC
		LIMIT 1`
	
	var sub types.Subscription
	err := s.db.QueryRow(ctx, query, customerID).Scan(
		&sub.ID, &sub.CustomerID, &sub.PlanID, &sub.Status,
		&sub.TrialStart, &sub.TrialEnd, &sub.CurrentPeriodStart, &sub.CurrentPeriodEnd,
		&sub.CancelAtPeriodEnd, &sub.CancelledAt, &sub.StripeSubscriptionID,
		&sub.RazorpaySubscriptionID, &sub.CreatedAt, &sub.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &sub, nil
}

func (s *Store) GetEntitlement(ctx context.Context, subscriptionID, featureID uuid.UUID) (*types.Entitlement, error) {
	query := `
		SELECT id, subscription_id, feature_id, quota_limit, quota_used, reset_period, last_reset, soft_limit_threshold, status, created_at, updated_at
		FROM entitlements
		WHERE subscription_id = $1 AND feature_id = $2`
	
	var ent types.Entitlement
	err := s.db.QueryRow(ctx, query, subscriptionID, featureID).Scan(
		&ent.ID, &ent.SubscriptionID, &ent.FeatureID, &ent.QuotaLimit,
		&ent.QuotaUsed, &ent.ResetPeriod, &ent.LastReset, &ent.SoftLimitThreshold,
		&ent.Status, &ent.CreatedAt, &ent.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &ent, nil
}

func (s *Store) UpdateEntitlementUsage(ctx context.Context, entitlementID uuid.UUID, usage int, status types.EntitlementStatus) error {
	query := `
		UPDATE entitlements 
		SET quota_used = $2, status = $3, updated_at = now()
		WHERE id = $1`
	
	_, err := s.db.Exec(ctx, query, entitlementID, usage, status)
	return err
}

func (s *Store) GetPricingTier(ctx context.Context, planID, featureID uuid.UUID) (*types.PricingTier, error) {
	query := `
		SELECT id, plan_id, feature_id, tier_type, base_price, currency, unit_price, min_units, max_units, created_at, updated_at
		FROM pricing_tiers
		WHERE plan_id = $1 AND feature_id = $2`
	
	var tier types.PricingTier
	err := s.db.QueryRow(ctx, query, planID, featureID).Scan(
		&tier.ID, &tier.PlanID, &tier.FeatureID, &tier.TierType,
		&tier.BasePrice, &tier.Currency, &tier.UnitPrice, &tier.MinUnits,
		&tier.MaxUnits, &tier.CreatedAt, &tier.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &tier, nil
}

func (s *Store) GetPricingOverride(ctx context.Context, customerID, featureID uuid.UUID) (*types.PricingOverride, error) {
	query := `
		SELECT id, customer_id, feature_id, override_type, value, currency, effective_from, effective_until, created_at, updated_at
		FROM pricing_overrides
		WHERE customer_id = $1 AND feature_id = $2 
		AND (effective_until IS NULL OR effective_until > now())
		ORDER BY created_at DESC
		LIMIT 1`
	
	row := s.db.QueryRow(ctx, query, customerID, featureID)
	var override types.PricingOverride
	
	err := row.Scan(
		&override.ID, &override.CustomerID, &override.FeatureID, &override.OverrideType,
		&override.Value, &override.Currency, &override.EffectiveFrom, &override.EffectiveUntil,
		&override.CreatedAt, &override.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &override, nil
}

func (s *Store) GetFeature(ctx context.Context, featureID uuid.UUID) (*types.Feature, error) {
	query := `
		SELECT id, product_id, name, description, feature_type, status, created_at, updated_at
		FROM features
		WHERE id = $1`
	
	var feature types.Feature
	err := s.db.QueryRow(ctx, query, featureID).Scan(
		&feature.ID, &feature.ProductID, &feature.Name, &feature.Description,
		&feature.FeatureType, &feature.Status, &feature.CreatedAt, &feature.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &feature, nil
}

func (s *Store) GetMetric(ctx context.Context, metricID uuid.UUID) (*types.Metric, error) {
	query := `
		SELECT id, feature_id, name, description, unit, aggregation_method, status, created_at, updated_at
		FROM metrics
		WHERE id = $1`
	
	var metric types.Metric
	err := s.db.QueryRow(ctx, query, metricID).Scan(
		&metric.ID, &metric.FeatureID, &metric.Name, &metric.Description,
		&metric.Unit, &metric.AggregationMethod, &metric.Status, &metric.CreatedAt, &metric.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &metric, nil
}

func (s *Store) CreateInvoice(ctx context.Context, invoice *types.Invoice) error {
	query := `
		INSERT INTO invoices (id, customer_id, subscription_id, invoice_number, status, currency, subtotal, discount_amount, credit_applied, tax_amount, total, amount_due, amount_paid, billing_period_start, billing_period_end, due_date, line_items)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)`
	
	_, err := s.db.Exec(ctx, query,
		invoice.ID, invoice.CustomerID, invoice.SubscriptionID, invoice.InvoiceNumber,
		invoice.Status, invoice.Currency, invoice.Subtotal, invoice.DiscountAmount,
		invoice.CreditApplied, invoice.TaxAmount, invoice.Total, invoice.AmountDue,
		invoice.AmountPaid, invoice.BillingPeriodStart, invoice.BillingPeriodEnd,
		invoice.DueDate, invoice.LineItems)
	return err
}

func (s *Store) UpdateInvoiceStatus(ctx context.Context, invoiceID uuid.UUID, status types.InvoiceStatus, paidAt *time.Time, amountPaid float64) error {
	query := `
		UPDATE invoices 
		SET status = $2, paid_at = $3, amount_paid = $4, updated_at = now()
		WHERE id = $1`
	
	_, err := s.db.Exec(ctx, query, invoiceID, status, paidAt, amountPaid)
	return err
}

func (s *Store) CreatePayment(ctx context.Context, payment *types.Payment) error {
	query := `
		INSERT INTO payments (id, invoice_id, customer_id, gateway, gateway_payment_id, amount, currency, status, failure_reason, gateway_fee, net_amount, processed_at, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`
	
	_, err := s.db.Exec(ctx, query,
		payment.ID, payment.InvoiceID, payment.CustomerID, payment.Gateway,
		payment.GatewayPaymentID, payment.Amount, payment.Currency, payment.Status,
		payment.FailureReason, payment.GatewayFee, payment.NetAmount, payment.ProcessedAt, payment.Metadata)
	return err
}

func (s *Store) UpdatePaymentStatus(ctx context.Context, paymentID uuid.UUID, status types.PaymentStatus, gatewayPaymentID *string, failureReason *string, processedAt *time.Time) error {
	query := `
		UPDATE payments 
		SET status = $2, gateway_payment_id = $3, failure_reason = $4, processed_at = $5, updated_at = now()
		WHERE id = $1`
	
	_, err := s.db.Exec(ctx, query, paymentID, status, gatewayPaymentID, failureReason, processedAt)
	return err
}

func (s *Store) GetActiveCredits(ctx context.Context, customerID uuid.UUID) (float64, error) {
	query := `
		SELECT COALESCE(SUM(balance), 0)
		FROM credits
		WHERE customer_id = $1 AND status = 'active' AND (expires_at IS NULL OR expires_at > now())`
	
	var totalCredits float64
	err := s.db.QueryRow(ctx, query, customerID).Scan(&totalCredits)
	return totalCredits, err
}

func (s *Store) ApplyCredits(ctx context.Context, customerID uuid.UUID, amount float64) error {
	query := `
		WITH credit_application AS (
			SELECT id, balance,
				CASE 
					WHEN balance >= $2 THEN $2
					ELSE balance
				END as applied_amount,
				CASE 
					WHEN balance >= $2 THEN balance - $2
					ELSE 0
				END as new_balance
			FROM credits
			WHERE customer_id = $1 AND status = 'active' AND balance > 0
			AND (expires_at IS NULL OR expires_at > now())
			ORDER BY expires_at ASC NULLS LAST, created_at ASC
		)
		UPDATE credits
		SET balance = credit_application.new_balance,
			status = CASE WHEN credit_application.new_balance = 0 THEN 'used' ELSE 'active' END,
			updated_at = now()
		FROM credit_application
		WHERE credits.id = credit_application.id`
	
	_, err := s.db.Exec(ctx, query, customerID, amount)
	return err
}

func (s *Store) GetCouponByCode(ctx context.Context, code string) (*types.Coupon, error) {
	query := `
		SELECT id, code, name, discount_type, discount_value, currency, max_redemptions, current_redemptions, valid_from, valid_until, applicable_plans, status, created_at, updated_at
		FROM coupons
		WHERE code = $1 AND status = 'active' 
		AND (valid_until IS NULL OR valid_until > now())
		AND (max_redemptions IS NULL OR current_redemptions < max_redemptions)`
	
	row := s.db.QueryRow(ctx, query, code)
	var coupon types.Coupon
	
	err := row.Scan(
		&coupon.ID, &coupon.Code, &coupon.Name, &coupon.DiscountType,
		&coupon.DiscountValue, &coupon.Currency, &coupon.MaxRedemptions,
		&coupon.CurrentRedemptions, &coupon.ValidFrom, &coupon.ValidUntil,
		&coupon.ApplicablePlans, &coupon.Status, &coupon.CreatedAt, &coupon.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &coupon, nil
}

func (s *Store) IncrementCouponUsage(ctx context.Context, couponID uuid.UUID) error {
	query := `
		UPDATE coupons 
		SET current_redemptions = current_redemptions + 1, updated_at = now()
		WHERE id = $1`
	
	_, err := s.db.Exec(ctx, query, couponID)
	return err
}

type PricingOverride struct {
	ID            uuid.UUID  `db:"id"`
	CustomerID    uuid.UUID  `db:"customer_id"`
	FeatureID     uuid.UUID  `db:"feature_id"`
	OverrideType  string     `db:"override_type"`
	Value         float64    `db:"value"`
	Currency      string     `db:"currency"`
	EffectiveFrom time.Time  `db:"effective_from"`
	EffectiveUntil *time.Time `db:"effective_until"`
	CreatedAt     time.Time  `db:"created_at"`
	UpdatedAt     time.Time  `db:"updated_at"`
}

type Coupon struct {
	ID                 uuid.UUID   `db:"id"`
	Code               string      `db:"code"`
	Name               string      `db:"name"`
	DiscountType       string      `db:"discount_type"`
	DiscountValue      float64     `db:"discount_value"`
	Currency           string      `db:"currency"`
	MaxRedemptions     *int        `db:"max_redemptions"`
	CurrentRedemptions int         `db:"current_redemptions"`
	ValidFrom          time.Time   `db:"valid_from"`
	ValidUntil         *time.Time  `db:"valid_until"`
	ApplicablePlans    []uuid.UUID `db:"applicable_plans"`
	Status             string      `db:"status"`
	CreatedAt          time.Time   `db:"created_at"`
	UpdatedAt          time.Time   `db:"updated_at"`
}