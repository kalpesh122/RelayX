package meter

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Meter struct {
	store *store.Store
	redis *redis.Client
}

func New(store *store.Store, redis *redis.Client) *Meter {
	return &Meter{
		store: store,
		redis: redis,
	}
}

func (m *Meter) Ingest(ctx context.Context, req types.MeterRequest) error {
	occurredAt := time.Now()
	if req.OccurredAt != nil {
		occurredAt = *req.OccurredAt
	}
	
	event := &types.MeteringEvent{
		ID:         uuid.New(),
		TenantID:   req.TenantID,
		FeatureID:  req.FeatureID,
		MetricID:   req.MetricID,
		EventID:    req.EventID,
		Value:      req.Value,
		Metadata:   req.Metadata,
		OccurredAt: occurredAt,
	}
	
	customer, err := m.store.GetCustomerByTenant(ctx, req.TenantID)
	if err != nil {
		return fmt.Errorf("failed to get customer: %w", err)
	}
	if customer != nil {
		event.CustomerID = &customer.ID
	}
	
	if err := m.store.CreateMeteringEvent(ctx, event); err != nil {
		return fmt.Errorf("failed to create metering event: %w", err)
	}
	
	cacheKey := fmt.Sprintf("meter:ingest:%s", req.TenantID)
	m.redis.Incr(ctx, cacheKey)
	m.redis.Expire(ctx, cacheKey, 5*time.Minute)
	
	if err := m.publishMeteringEvent(ctx, event); err != nil {
		return fmt.Errorf("failed to publish event: %w", err)
	}
	
	return nil
}

func (m *Meter) ProcessBatch(ctx context.Context, batchSize int) error {
	events, err := m.store.GetUnprocessedMeteringEvents(ctx, batchSize)
	if err != nil {
		return fmt.Errorf("failed to get unprocessed events: %w", err)
	}
	
	if len(events) == 0 {
		return nil
	}
	
	aggregator := NewAggregator(m.store)
	
	for _, event := range events {
		if err := aggregator.ProcessEvent(ctx, event); err != nil {
			return fmt.Errorf("failed to process event %s: %w", event.ID, err)
		}
	}
	
	var eventIDs []uuid.UUID
	for _, event := range events {
		eventIDs = append(eventIDs, event.ID)
	}
	
	if err := m.store.MarkMeteringEventsProcessed(ctx, eventIDs); err != nil {
		return fmt.Errorf("failed to mark events processed: %w", err)
	}
	
	return nil
}

func (m *Meter) publishMeteringEvent(ctx context.Context, event *types.MeteringEvent) error {
	channel := fmt.Sprintf("meter:events:%s", event.TenantID)
	
	payload := map[string]interface{}{
		"event_id":   event.EventID,
		"tenant_id":  event.TenantID,
		"feature_id": event.FeatureID,
		"metric_id":  event.MetricID,
		"value":      event.Value,
		"occurred_at": event.OccurredAt.Unix(),
	}
	
	return m.redis.Publish(ctx, channel, payload).Err()
}

type Aggregator struct {
	store *store.Store
}

func NewAggregator(store *store.Store) *Aggregator {
	return &Aggregator{store: store}
}

func (a *Aggregator) ProcessEvent(ctx context.Context, event types.MeteringEvent) error {
	if event.CustomerID == nil {
		return fmt.Errorf("event %s has no customer_id", event.EventID)
	}
	
	customer, err := a.store.GetCustomerByTenant(ctx, event.TenantID)
	if err != nil {
		return fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return fmt.Errorf("customer not found for tenant %s", event.TenantID)
	}
	
	subscription, err := a.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return fmt.Errorf("no active subscription for customer %s", customer.ID)
	}
	
	metric, err := a.store.GetMetric(ctx, event.MetricID)
	if err != nil {
		return fmt.Errorf("failed to get metric: %w", err)
	}
	if metric == nil {
		return fmt.Errorf("metric not found: %s", event.MetricID)
	}
	
	periodStart, periodEnd := a.getBillingPeriod(subscription.CurrentPeriodStart, subscription.CurrentPeriodEnd, event.OccurredAt)
	
	existingSnapshots, err := a.store.GetUsageSnapshots(ctx, subscription.ID, periodStart, periodEnd)
	if err != nil {
		return fmt.Errorf("failed to get existing snapshots: %w", err)
	}
	
	var currentSnapshot *types.UsageSnapshot
	for _, snapshot := range existingSnapshots {
		if snapshot.FeatureID == event.FeatureID && snapshot.MetricID == event.MetricID {
			currentSnapshot = &snapshot
			break
		}
	}
	
	var newUsageValue float64
	if currentSnapshot != nil {
		newUsageValue = a.aggregateValue(currentSnapshot.UsageValue, event.Value, metric.AggregationMethod)
	} else {
		newUsageValue = event.Value
	}
	
	pricingTier, err := a.store.GetPricingTier(ctx, subscription.PlanID, event.FeatureID)
	if err != nil {
		return fmt.Errorf("failed to get pricing tier: %w", err)
	}
	
	billableValue := newUsageValue
	tierBreakdown := types.JSONB{}
	
	if pricingTier != nil {
		billableValue, tierBreakdown = a.calculateBillableValue(newUsageValue, pricingTier)
	}
	
	snapshot := &types.UsageSnapshot{
		ID:             uuid.New(),
		SubscriptionID: subscription.ID,
		FeatureID:      event.FeatureID,
		MetricID:       event.MetricID,
		PeriodStart:    periodStart,
		PeriodEnd:      periodEnd,
		UsageValue:     newUsageValue,
		BillableValue:  billableValue,
		TierBreakdown:  tierBreakdown,
	}
	
	if err := a.store.CreateUsageSnapshot(ctx, snapshot); err != nil {
		return fmt.Errorf("failed to create usage snapshot: %w", err)
	}
	
	entitlement, err := a.store.GetEntitlement(ctx, subscription.ID, event.FeatureID)
	if err != nil {
		return fmt.Errorf("failed to get entitlement: %w", err)
	}
	
	if entitlement != nil && entitlement.QuotaLimit != nil {
		newQuotaUsed := int(newUsageValue)
		status := a.calculateEntitlementStatus(newQuotaUsed, *entitlement.QuotaLimit, entitlement.SoftLimitThreshold)
		
		if err := a.store.UpdateEntitlementUsage(ctx, entitlement.ID, newQuotaUsed, status); err != nil {
			return fmt.Errorf("failed to update entitlement usage: %w", err)
		}
	}
	
	return nil
}

func (a *Aggregator) getBillingPeriod(currentStart, currentEnd, occurredAt time.Time) (time.Time, time.Time) {
	if occurredAt.After(currentStart) && occurredAt.Before(currentEnd) {
		return currentStart, currentEnd
	}
	
	return currentStart, currentEnd
}

func (a *Aggregator) aggregateValue(currentValue, newValue float64, method types.MetricAggregation) float64 {
	switch method {
	case types.MetricSum, types.MetricCount:
		return currentValue + newValue
	case types.MetricMax:
		if newValue > currentValue {
			return newValue
		}
		return currentValue
	case types.MetricAvg:
		return (currentValue + newValue) / 2
	default:
		return currentValue + newValue
	}
}

func (a *Aggregator) calculateBillableValue(usage float64, tier *types.PricingTier) (float64, types.JSONB) {
	breakdown := types.JSONB{}
	
	switch tier.TierType {
	case types.TierFlat:
		breakdown["tier_type"] = "flat"
		breakdown["base_price"] = tier.BasePrice
		return tier.BasePrice, breakdown
		
	case types.TierTiered, types.TierVolume:
		if tier.UnitPrice == nil {
			return 0, breakdown
		}
		
		billableAmount := usage * (*tier.UnitPrice)
		if tier.MaxUnits != nil && usage > float64(*tier.MaxUnits) {
			billableAmount = float64(*tier.MaxUnits) * (*tier.UnitPrice)
		}
		
		breakdown["tier_type"] = string(tier.TierType)
		breakdown["usage"] = usage
		breakdown["unit_price"] = *tier.UnitPrice
		breakdown["billable_amount"] = billableAmount
		
		return billableAmount, breakdown
		
	default:
		return usage, breakdown
	}
}

func (a *Aggregator) calculateEntitlementStatus(used, limit int, softThreshold *float64) types.EntitlementStatus {
	if used >= limit {
		return types.EntitlementHardCap
	}
	
	if softThreshold != nil {
		softLimit := int(float64(limit) * (*softThreshold))
		if used >= softLimit {
			return types.EntitlementWarn
		}
	}
	
	return types.EntitlementActive
}