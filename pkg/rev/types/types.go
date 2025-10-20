package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type MetricAggregation string

const (
	MetricSum   MetricAggregation = "sum"
	MetricMax   MetricAggregation = "max"
	MetricAvg   MetricAggregation = "avg"
	MetricCount MetricAggregation = "count"
)

type FeatureType string

const (
	FeatureUsage   FeatureType = "usage"
	FeatureQuota   FeatureType = "quota"
	FeatureBoolean FeatureType = "boolean"
)

type TierType string

const (
	TierFlat      TierType = "flat"
	TierTiered    TierType = "tiered"
	TierVolume    TierType = "volume"
	TierGraduated TierType = "graduated"
)

type BillingCycle string

const (
	BillingMonthly    BillingCycle = "monthly"
	BillingYearly     BillingCycle = "yearly"
	BillingUsageBased BillingCycle = "usage_based"
)

type SubscriptionStatus string

const (
	SubscriptionActive    SubscriptionStatus = "active"
	SubscriptionTrialing  SubscriptionStatus = "trialing"
	SubscriptionPastDue   SubscriptionStatus = "past_due"
	SubscriptionCancelled SubscriptionStatus = "cancelled"
	SubscriptionUnpaid    SubscriptionStatus = "unpaid"
)

type EntitlementStatus string

const (
	EntitlementActive  EntitlementStatus = "active"
	EntitlementWarn    EntitlementStatus = "warn"
	EntitlementSoftCap EntitlementStatus = "softcap"
	EntitlementHardCap EntitlementStatus = "hardcap"
)

type InvoiceStatus string

const (
	InvoiceDraft         InvoiceStatus = "draft"
	InvoiceOpen          InvoiceStatus = "open"
	InvoicePaid          InvoiceStatus = "paid"
	InvoiceVoid          InvoiceStatus = "void"
	InvoiceUncollectible InvoiceStatus = "uncollectible"
)

type PaymentStatus string

const (
	PaymentPending    PaymentStatus = "pending"
	PaymentProcessing PaymentStatus = "processing"
	PaymentSucceeded  PaymentStatus = "succeeded"
	PaymentFailed     PaymentStatus = "failed"
	PaymentCancelled  PaymentStatus = "cancelled"
	PaymentRefunded   PaymentStatus = "refunded"
)

type PaymentGateway string

const (
	GatewayStripe   PaymentGateway = "stripe"
	GatewayRazorpay PaymentGateway = "razorpay"
)

type JSONB map[string]interface{}

func (j JSONB) Value() (driver.Value, error) {
	return json.Marshal(j)
}

func (j *JSONB) Scan(value interface{}) error {
	if value == nil {
		*j = JSONB{}
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return fmt.Errorf("cannot scan %T into JSONB", value)
	}
	return json.Unmarshal(bytes, j)
}

type Product struct {
	ID          uuid.UUID `json:"id" db:"id"`
	Name        string    `json:"name" db:"name"`
	Description *string   `json:"description" db:"description"`
	Status      string    `json:"status" db:"status"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

type Feature struct {
	ID          uuid.UUID   `json:"id" db:"id"`
	ProductID   uuid.UUID   `json:"product_id" db:"product_id"`
	Name        string      `json:"name" db:"name"`
	Description *string     `json:"description" db:"description"`
	FeatureType FeatureType `json:"feature_type" db:"feature_type"`
	Status      string      `json:"status" db:"status"`
	CreatedAt   time.Time   `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time   `json:"updated_at" db:"updated_at"`
}

type Metric struct {
	ID                uuid.UUID         `json:"id" db:"id"`
	FeatureID         uuid.UUID         `json:"feature_id" db:"feature_id"`
	Name              string            `json:"name" db:"name"`
	Description       *string           `json:"description" db:"description"`
	Unit              string            `json:"unit" db:"unit"`
	AggregationMethod MetricAggregation `json:"aggregation_method" db:"aggregation_method"`
	Status            string            `json:"status" db:"status"`
	CreatedAt         time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time         `json:"updated_at" db:"updated_at"`
}

type Plan struct {
	ID               uuid.UUID    `json:"id" db:"id"`
	Name             string       `json:"name" db:"name"`
	Description      *string      `json:"description" db:"description"`
	BillingCycle     BillingCycle `json:"billing_cycle" db:"billing_cycle"`
	Status           string       `json:"status" db:"status"`
	TrialPeriodDays  int          `json:"trial_period_days" db:"trial_period_days"`
	CreatedAt        time.Time    `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time    `json:"updated_at" db:"updated_at"`
}

type PricingTier struct {
	ID        uuid.UUID `json:"id" db:"id"`
	PlanID    uuid.UUID `json:"plan_id" db:"plan_id"`
	FeatureID uuid.UUID `json:"feature_id" db:"feature_id"`
	TierType  TierType  `json:"tier_type" db:"tier_type"`
	BasePrice float64   `json:"base_price" db:"base_price"`
	Currency  string    `json:"currency" db:"currency"`
	UnitPrice *float64  `json:"unit_price" db:"unit_price"`
	MinUnits  int       `json:"min_units" db:"min_units"`
	MaxUnits  *int      `json:"max_units" db:"max_units"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type Customer struct {
	ID                   uuid.UUID  `json:"id" db:"id"`
	TenantID             string     `json:"tenant_id" db:"tenant_id"`
	Name                 string     `json:"name" db:"name"`
	Email                string     `json:"email" db:"email"`
	BillingEmail         *string    `json:"billing_email" db:"billing_email"`
	PaymentMethodID      *string    `json:"payment_method_id" db:"payment_method_id"`
	StripeCustomerID     *string    `json:"stripe_customer_id" db:"stripe_customer_id"`
	RazorpayCustomerID   *string    `json:"razorpay_customer_id" db:"razorpay_customer_id"`
	Status               string     `json:"status" db:"status"`
	CreatedAt            time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt            time.Time  `json:"updated_at" db:"updated_at"`
}

type Subscription struct {
	ID                      uuid.UUID          `json:"id" db:"id"`
	CustomerID              uuid.UUID          `json:"customer_id" db:"customer_id"`
	PlanID                  uuid.UUID          `json:"plan_id" db:"plan_id"`
	Status                  SubscriptionStatus `json:"status" db:"status"`
	TrialStart              *time.Time         `json:"trial_start" db:"trial_start"`
	TrialEnd                *time.Time         `json:"trial_end" db:"trial_end"`
	CurrentPeriodStart      time.Time          `json:"current_period_start" db:"current_period_start"`
	CurrentPeriodEnd        time.Time          `json:"current_period_end" db:"current_period_end"`
	CancelAtPeriodEnd       bool               `json:"cancel_at_period_end" db:"cancel_at_period_end"`
	CancelledAt             *time.Time         `json:"cancelled_at" db:"cancelled_at"`
	StripeSubscriptionID    *string            `json:"stripe_subscription_id" db:"stripe_subscription_id"`
	RazorpaySubscriptionID  *string            `json:"razorpay_subscription_id" db:"razorpay_subscription_id"`
	CreatedAt               time.Time          `json:"created_at" db:"created_at"`
	UpdatedAt               time.Time          `json:"updated_at" db:"updated_at"`
}

type Entitlement struct {
	ID                   uuid.UUID         `json:"id" db:"id"`
	SubscriptionID       uuid.UUID         `json:"subscription_id" db:"subscription_id"`
	FeatureID            uuid.UUID         `json:"feature_id" db:"feature_id"`
	QuotaLimit           *int              `json:"quota_limit" db:"quota_limit"`
	QuotaUsed            int               `json:"quota_used" db:"quota_used"`
	ResetPeriod          *string           `json:"reset_period" db:"reset_period"`
	LastReset            *time.Time        `json:"last_reset" db:"last_reset"`
	SoftLimitThreshold   *float64          `json:"soft_limit_threshold" db:"soft_limit_threshold"`
	Status               EntitlementStatus `json:"status" db:"status"`
	CreatedAt            time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt            time.Time         `json:"updated_at" db:"updated_at"`
}

type MeteringEvent struct {
	ID         uuid.UUID  `json:"id" db:"id"`
	TenantID   string     `json:"tenant_id" db:"tenant_id"`
	CustomerID *uuid.UUID `json:"customer_id" db:"customer_id"`
	FeatureID  uuid.UUID  `json:"feature_id" db:"feature_id"`
	MetricID   uuid.UUID  `json:"metric_id" db:"metric_id"`
	EventID    string     `json:"event_id" db:"event_id"`
	Value      float64    `json:"value" db:"value"`
	Metadata   JSONB      `json:"metadata" db:"metadata"`
	OccurredAt time.Time  `json:"occurred_at" db:"occurred_at"`
	IngestedAt time.Time  `json:"ingested_at" db:"ingested_at"`
	Processed  bool       `json:"processed" db:"processed"`
}

type UsageSnapshot struct {
	ID             uuid.UUID `json:"id" db:"id"`
	SubscriptionID uuid.UUID `json:"subscription_id" db:"subscription_id"`
	FeatureID      uuid.UUID `json:"feature_id" db:"feature_id"`
	MetricID       uuid.UUID `json:"metric_id" db:"metric_id"`
	PeriodStart    time.Time `json:"period_start" db:"period_start"`
	PeriodEnd      time.Time `json:"period_end" db:"period_end"`
	UsageValue     float64   `json:"usage_value" db:"usage_value"`
	BillableValue  float64   `json:"billable_value" db:"billable_value"`
	TierBreakdown  JSONB     `json:"tier_breakdown" db:"tier_breakdown"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time `json:"updated_at" db:"updated_at"`
}

type Invoice struct {
	ID                    uuid.UUID     `json:"id" db:"id"`
	CustomerID            uuid.UUID     `json:"customer_id" db:"customer_id"`
	SubscriptionID        uuid.UUID     `json:"subscription_id" db:"subscription_id"`
	InvoiceNumber         string        `json:"invoice_number" db:"invoice_number"`
	Status                InvoiceStatus `json:"status" db:"status"`
	Currency              string        `json:"currency" db:"currency"`
	Subtotal              float64       `json:"subtotal" db:"subtotal"`
	DiscountAmount        float64       `json:"discount_amount" db:"discount_amount"`
	CreditApplied         float64       `json:"credit_applied" db:"credit_applied"`
	TaxAmount             float64       `json:"tax_amount" db:"tax_amount"`
	Total                 float64       `json:"total" db:"total"`
	AmountDue             float64       `json:"amount_due" db:"amount_due"`
	AmountPaid            float64       `json:"amount_paid" db:"amount_paid"`
	BillingPeriodStart    time.Time     `json:"billing_period_start" db:"billing_period_start"`
	BillingPeriodEnd      time.Time     `json:"billing_period_end" db:"billing_period_end"`
	DueDate               time.Time     `json:"due_date" db:"due_date"`
	PaidAt                *time.Time    `json:"paid_at" db:"paid_at"`
	FinalizedAt           *time.Time    `json:"finalized_at" db:"finalized_at"`
	StripeInvoiceID       *string       `json:"stripe_invoice_id" db:"stripe_invoice_id"`
	RazorpayInvoiceID     *string       `json:"razorpay_invoice_id" db:"razorpay_invoice_id"`
	LineItems             JSONB         `json:"line_items" db:"line_items"`
	CreatedAt             time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt             time.Time     `json:"updated_at" db:"updated_at"`
}

type Payment struct {
	ID                uuid.UUID      `json:"id" db:"id"`
	InvoiceID         uuid.UUID      `json:"invoice_id" db:"invoice_id"`
	CustomerID        uuid.UUID      `json:"customer_id" db:"customer_id"`
	Gateway           PaymentGateway `json:"gateway" db:"gateway"`
	GatewayPaymentID  *string        `json:"gateway_payment_id" db:"gateway_payment_id"`
	Amount            float64        `json:"amount" db:"amount"`
	Currency          string         `json:"currency" db:"currency"`
	Status            PaymentStatus  `json:"status" db:"status"`
	FailureReason     *string        `json:"failure_reason" db:"failure_reason"`
	GatewayFee        float64        `json:"gateway_fee" db:"gateway_fee"`
	NetAmount         *float64       `json:"net_amount" db:"net_amount"`
	ProcessedAt       *time.Time     `json:"processed_at" db:"processed_at"`
	RefundedAt        *time.Time     `json:"refunded_at" db:"refunded_at"`
	RefundReason      *string        `json:"refund_reason" db:"refund_reason"`
	Metadata          JSONB          `json:"metadata" db:"metadata"`
	CreatedAt         time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at" db:"updated_at"`
}

type MeterRequest struct {
	TenantID   string                 `json:"tenant_id"`
	EventID    string                 `json:"event_id"`
	FeatureID  uuid.UUID              `json:"feature_id"`
	MetricID   uuid.UUID              `json:"metric_id"`
	Value      float64                `json:"value"`
	OccurredAt *time.Time             `json:"occurred_at,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

type UsageRequest struct {
	TenantID   string     `json:"tenant_id"`
	FeatureID  *uuid.UUID `json:"feature_id,omitempty"`
	MetricID   *uuid.UUID `json:"metric_id,omitempty"`
	PeriodStart *time.Time `json:"period_start,omitempty"`
	PeriodEnd   *time.Time `json:"period_end,omitempty"`
}

type UsageResponse struct {
	TenantID      string            `json:"tenant_id"`
	Usage         []FeatureUsage    `json:"usage"`
	BillingPeriod *BillingPeriod    `json:"billing_period,omitempty"`
}

type FeatureUsage struct {
	FeatureID     uuid.UUID     `json:"feature_id"`
	FeatureName   string        `json:"feature_name"`
	Metrics       []MetricUsage `json:"metrics"`
}

type MetricUsage struct {
	MetricID      uuid.UUID `json:"metric_id"`
	MetricName    string    `json:"metric_name"`
	Unit          string    `json:"unit"`
	UsageValue    float64   `json:"usage_value"`
	BillableValue float64   `json:"billable_value"`
	QuotaLimit    *int      `json:"quota_limit,omitempty"`
	QuotaUsed     int       `json:"quota_used"`
}

type BillingPeriod struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

type EntitlementCheckRequest struct {
	TenantID  string    `json:"tenant_id"`
	FeatureID uuid.UUID `json:"feature_id"`
	Usage     *float64  `json:"usage,omitempty"`
}

type EntitlementCheckResponse struct {
	Allowed         bool              `json:"allowed"`
	Status          EntitlementStatus `json:"status"`
	QuotaLimit      *int              `json:"quota_limit,omitempty"`
	QuotaUsed       int               `json:"quota_used"`
	QuotaRemaining  *int              `json:"quota_remaining,omitempty"`
	ResetAt         *time.Time        `json:"reset_at,omitempty"`
	WarningMessage  *string           `json:"warning_message,omitempty"`
}

type QuoteRequest struct {
	TenantID         string                 `json:"tenant_id"`
	PlanID           *uuid.UUID             `json:"plan_id,omitempty"`
	Features         []FeatureQuoteRequest  `json:"features,omitempty"`
	BillingPeriod    *BillingPeriod         `json:"billing_period,omitempty"`
	CouponCode       *string                `json:"coupon_code,omitempty"`
	ApplyCredits     bool                   `json:"apply_credits"`
}

type FeatureQuoteRequest struct {
	FeatureID     uuid.UUID `json:"feature_id"`
	EstimatedUsage float64  `json:"estimated_usage"`
}

type QuoteResponse struct {
	TenantID       string         `json:"tenant_id"`
	PlanID         *uuid.UUID     `json:"plan_id,omitempty"`
	Currency       string         `json:"currency"`
	Subtotal       float64        `json:"subtotal"`
	DiscountAmount float64        `json:"discount_amount"`
	CreditApplied  float64        `json:"credit_applied"`
	TaxAmount      float64        `json:"tax_amount"`
	Total          float64        `json:"total"`
	LineItems      []QuoteLineItem `json:"line_items"`
	BillingPeriod  BillingPeriod  `json:"billing_period"`
}

type QuoteLineItem struct {
	FeatureID     uuid.UUID `json:"feature_id"`
	FeatureName   string    `json:"feature_name"`
	MetricID      uuid.UUID `json:"metric_id"`
	MetricName    string    `json:"metric_name"`
	Quantity      float64   `json:"quantity"`
	UnitPrice     float64   `json:"unit_price"`
	Amount        float64   `json:"amount"`
	TierBreakdown JSONB     `json:"tier_breakdown,omitempty"`
}