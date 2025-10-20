package price

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Engine struct {
	store *store.Store
}

func New(store *store.Store) *Engine {
	return &Engine{store: store}
}

func (e *Engine) GenerateQuote(ctx context.Context, req types.QuoteRequest) (*types.QuoteResponse, error) {
	customer, err := e.store.GetCustomerByTenant(ctx, req.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return nil, fmt.Errorf("customer not found for tenant %s", req.TenantID)
	}
	
	subscription, err := e.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	
	var planID uuid.UUID
	if req.PlanID != nil {
		planID = *req.PlanID
	} else if subscription != nil {
		planID = subscription.PlanID
	} else {
		return nil, fmt.Errorf("no plan specified and no active subscription")
	}
	
	billingPeriod := e.getDefaultBillingPeriod()
	if req.BillingPeriod != nil {
		billingPeriod = *req.BillingPeriod
	} else if subscription != nil {
		billingPeriod = types.BillingPeriod{
			Start: subscription.CurrentPeriodStart,
			End:   subscription.CurrentPeriodEnd,
		}
	}
	
	var lineItems []types.QuoteLineItem
	var subtotal float64
	
	if len(req.Features) > 0 {
		for _, featureReq := range req.Features {
			lineItem, err := e.calculateFeaturePrice(ctx, customer.ID, planID, featureReq.FeatureID, featureReq.EstimatedUsage)
			if err != nil {
				return nil, fmt.Errorf("failed to calculate price for feature %s: %w", featureReq.FeatureID, err)
			}
			if lineItem != nil {
				lineItems = append(lineItems, *lineItem)
				subtotal += lineItem.Amount
			}
		}
	} else {
		allLineItems, err := e.calculateAllFeaturePrices(ctx, customer.ID, planID, billingPeriod)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate all feature prices: %w", err)
		}
		for _, item := range allLineItems {
			lineItems = append(lineItems, item)
			subtotal += item.Amount
		}
	}
	
	var discountAmount float64
	var coupon *store.Coupon
	if req.CouponCode != nil {
		coupon, err = e.store.GetCouponByCode(ctx, *req.CouponCode)
		if err != nil {
			return nil, fmt.Errorf("failed to get coupon: %w", err)
		}
		if coupon != nil {
			discountAmount = e.calculateDiscount(subtotal, coupon)
		}
	}
	
	var creditApplied float64
	if req.ApplyCredits {
		availableCredits, err := e.store.GetActiveCredits(ctx, customer.ID)
		if err != nil {
			return nil, fmt.Errorf("failed to get credits: %w", err)
		}
		creditApplied = min(availableCredits, subtotal-discountAmount)
	}
	
	taxAmount := e.calculateTax(subtotal - discountAmount)
	total := subtotal - discountAmount - creditApplied + taxAmount
	
	response := &types.QuoteResponse{
		TenantID:       req.TenantID,
		PlanID:         &planID,
		Currency:       "USD",
		Subtotal:       subtotal,
		DiscountAmount: discountAmount,
		CreditApplied:  creditApplied,
		TaxAmount:      taxAmount,
		Total:          max(0, total),
		LineItems:      lineItems,
		BillingPeriod:  billingPeriod,
	}
	
	return response, nil
}

func (e *Engine) calculateFeaturePrice(ctx context.Context, customerID, planID, featureID uuid.UUID, estimatedUsage float64) (*types.QuoteLineItem, error) {
	feature, err := e.store.GetFeature(ctx, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature: %w", err)
	}
	if feature == nil {
		return nil, fmt.Errorf("feature not found: %s", featureID)
	}
	
	override, err := e.store.GetPricingOverride(ctx, customerID, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get pricing override: %w", err)
	}
	
	if override != nil {
		return e.calculateOverridePrice(feature, override, estimatedUsage)
	}
	
	pricingTier, err := e.store.GetPricingTier(ctx, planID, featureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get pricing tier: %w", err)
	}
	if pricingTier == nil {
		return nil, nil
	}
	
	return e.calculateTierPrice(feature, pricingTier, estimatedUsage)
}

func (e *Engine) calculateTierPrice(feature *types.Feature, tier *types.PricingTier, usage float64) (*types.QuoteLineItem, error) {
	var amount float64
	var tierBreakdown types.JSONB
	
	switch tier.TierType {
	case types.TierFlat:
		amount = tier.BasePrice
		tierBreakdown = types.JSONB{
			"tier_type":  "flat",
			"base_price": tier.BasePrice,
		}
		
	case types.TierTiered:
		if tier.UnitPrice == nil {
			return nil, fmt.Errorf("unit price required for tiered pricing")
		}
		
		billableUsage := usage
		if tier.MaxUnits != nil && usage > float64(*tier.MaxUnits) {
			billableUsage = float64(*tier.MaxUnits)
		}
		
		amount = tier.BasePrice + (billableUsage * (*tier.UnitPrice))
		tierBreakdown = types.JSONB{
			"tier_type":      "tiered",
			"base_price":     tier.BasePrice,
			"unit_price":     *tier.UnitPrice,
			"usage":          usage,
			"billable_usage": billableUsage,
			"amount":         amount,
		}
		
	case types.TierVolume:
		if tier.UnitPrice == nil {
			return nil, fmt.Errorf("unit price required for volume pricing")
		}
		
		amount = usage * (*tier.UnitPrice)
		if tier.MaxUnits != nil && usage > float64(*tier.MaxUnits) {
			amount = float64(*tier.MaxUnits) * (*tier.UnitPrice)
		}
		
		tierBreakdown = types.JSONB{
			"tier_type":  "volume",
			"unit_price": *tier.UnitPrice,
			"usage":      usage,
			"amount":     amount,
		}
		
	case types.TierGraduated:
		amount, tierBreakdown = e.calculateGraduatedPrice(tier, usage)
		
	default:
		return nil, fmt.Errorf("unsupported tier type: %s", tier.TierType)
	}
	
	lineItem := &types.QuoteLineItem{
		FeatureID:     feature.ID,
		FeatureName:   feature.Name,
		Quantity:      usage,
		UnitPrice:     0,
		Amount:        amount,
		TierBreakdown: tierBreakdown,
	}
	
	if tier.UnitPrice != nil {
		lineItem.UnitPrice = *tier.UnitPrice
	}
	
	return lineItem, nil
}

func (e *Engine) calculateOverridePrice(feature *types.Feature, override *store.PricingOverride, usage float64) (*types.QuoteLineItem, error) {
	var amount float64
	
	switch override.OverrideType {
	case "flat_rate":
		amount = override.Value
	case "unit_price":
		amount = usage * override.Value
	case "quota_limit":
		amount = 0
	default:
		return nil, fmt.Errorf("unsupported override type: %s", override.OverrideType)
	}
	
	return &types.QuoteLineItem{
		FeatureID:   feature.ID,
		FeatureName: feature.Name,
		Quantity:    usage,
		UnitPrice:   override.Value,
		Amount:      amount,
		TierBreakdown: types.JSONB{
			"override_type": override.OverrideType,
			"override_value": override.Value,
		},
	}, nil
}

func (e *Engine) calculateGraduatedPrice(tier *types.PricingTier, usage float64) (float64, types.JSONB) {
	tiers := []struct {
		from     float64
		to       float64
		unitPrice float64
	}{
		{0, 100, 0.10},
		{100, 1000, 0.08},
		{1000, 10000, 0.06},
		{10000, -1, 0.04},
	}
	
	var totalAmount float64
	var breakdown []map[string]interface{}
	
	remainingUsage := usage
	
	for _, t := range tiers {
		if remainingUsage <= 0 {
			break
		}
		
		var tierUsage float64
		if t.to == -1 {
			tierUsage = remainingUsage
		} else {
			tierUsage = min(remainingUsage, t.to-t.from)
		}
		
		tierAmount := tierUsage * t.unitPrice
		totalAmount += tierAmount
		
		breakdown = append(breakdown, map[string]interface{}{
			"from":       t.from,
			"to":         t.to,
			"unit_price": t.unitPrice,
			"usage":      tierUsage,
			"amount":     tierAmount,
		})
		
		remainingUsage -= tierUsage
	}
	
	return totalAmount, types.JSONB{
		"tier_type": "graduated",
		"tiers":     breakdown,
		"total":     totalAmount,
	}
}

func (e *Engine) calculateAllFeaturePrices(ctx context.Context, customerID, planID uuid.UUID, billingPeriod types.BillingPeriod) ([]types.QuoteLineItem, error) {
	subscription, err := e.store.GetActiveSubscription(ctx, customerID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return []types.QuoteLineItem{}, nil
	}
	
	snapshots, err := e.store.GetUsageSnapshots(ctx, subscription.ID, billingPeriod.Start, billingPeriod.End)
	if err != nil {
		return nil, fmt.Errorf("failed to get usage snapshots: %w", err)
	}
	
	featureUsageMap := make(map[uuid.UUID]float64)
	for _, snapshot := range snapshots {
		featureUsageMap[snapshot.FeatureID] += snapshot.UsageValue
	}
	
	var lineItems []types.QuoteLineItem
	for featureID, usage := range featureUsageMap {
		lineItem, err := e.calculateFeaturePrice(ctx, customerID, planID, featureID, usage)
		if err != nil {
			return nil, fmt.Errorf("failed to calculate price for feature %s: %w", featureID, err)
		}
		if lineItem != nil {
			lineItems = append(lineItems, *lineItem)
		}
	}
	
	return lineItems, nil
}

func (e *Engine) calculateDiscount(subtotal float64, coupon *store.Coupon) float64 {
	switch coupon.DiscountType {
	case "percentage":
		return subtotal * (coupon.DiscountValue / 100)
	case "fixed_amount":
		return min(coupon.DiscountValue, subtotal)
	default:
		return 0
	}
}

func (e *Engine) calculateTax(amount float64) float64 {
	taxRate := 0.08
	return amount * taxRate
}

func (e *Engine) getDefaultBillingPeriod() types.BillingPeriod {
	now := time.Now()
	return types.BillingPeriod{
		Start: now.Truncate(24 * time.Hour),
		End:   now.AddDate(0, 1, 0).Truncate(24 * time.Hour),
	}
}

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func max(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}