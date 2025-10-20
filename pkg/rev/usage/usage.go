package usage

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Service struct {
	store *store.Store
}

func New(store *store.Store) *Service {
	return &Service{store: store}
}

func (s *Service) GetUsage(ctx context.Context, req types.UsageRequest) (*types.UsageResponse, error) {
	customer, err := s.store.GetCustomerByTenant(ctx, req.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return nil, fmt.Errorf("customer not found for tenant %s", req.TenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return &types.UsageResponse{
			TenantID: req.TenantID,
			Usage:    []types.FeatureUsage{},
		}, nil
	}
	
	periodStart := subscription.CurrentPeriodStart
	periodEnd := subscription.CurrentPeriodEnd
	
	if req.PeriodStart != nil {
		periodStart = *req.PeriodStart
	}
	if req.PeriodEnd != nil {
		periodEnd = *req.PeriodEnd
	}
	
	snapshots, err := s.store.GetUsageSnapshots(ctx, subscription.ID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("failed to get usage snapshots: %w", err)
	}
	
	featureMap := make(map[uuid.UUID]*types.FeatureUsage)
	
	for _, snapshot := range snapshots {
		if req.FeatureID != nil && snapshot.FeatureID != *req.FeatureID {
			continue
		}
		if req.MetricID != nil && snapshot.MetricID != *req.MetricID {
			continue
		}
		
		feature, err := s.store.GetFeature(ctx, snapshot.FeatureID)
		if err != nil {
			return nil, fmt.Errorf("failed to get feature %s: %w", snapshot.FeatureID, err)
		}
		if feature == nil {
			continue
		}
		
		metric, err := s.store.GetMetric(ctx, snapshot.MetricID)
		if err != nil {
			return nil, fmt.Errorf("failed to get metric %s: %w", snapshot.MetricID, err)
		}
		if metric == nil {
			continue
		}
		
		entitlement, err := s.store.GetEntitlement(ctx, subscription.ID, snapshot.FeatureID)
		if err != nil {
			return nil, fmt.Errorf("failed to get entitlement: %w", err)
		}
		
		featureUsage, exists := featureMap[snapshot.FeatureID]
		if !exists {
			featureUsage = &types.FeatureUsage{
				FeatureID:   snapshot.FeatureID,
				FeatureName: feature.Name,
				Metrics:     []types.MetricUsage{},
			}
			featureMap[snapshot.FeatureID] = featureUsage
		}
		
		metricUsage := types.MetricUsage{
			MetricID:      snapshot.MetricID,
			MetricName:    metric.Name,
			Unit:          metric.Unit,
			UsageValue:    snapshot.UsageValue,
			BillableValue: snapshot.BillableValue,
		}
		
		if entitlement != nil {
			metricUsage.QuotaLimit = entitlement.QuotaLimit
			metricUsage.QuotaUsed = entitlement.QuotaUsed
		}
		
		featureUsage.Metrics = append(featureUsage.Metrics, metricUsage)
	}
	
	var usageList []types.FeatureUsage
	for _, featureUsage := range featureMap {
		usageList = append(usageList, *featureUsage)
	}
	
	response := &types.UsageResponse{
		TenantID: req.TenantID,
		Usage:    usageList,
		BillingPeriod: &types.BillingPeriod{
			Start: periodStart,
			End:   periodEnd,
		},
	}
	
	return response, nil
}

func (s *Service) GetCurrentUsage(ctx context.Context, tenantID string, featureID uuid.UUID) (float64, error) {
	customer, err := s.store.GetCustomerByTenant(ctx, tenantID)
	if err != nil {
		return 0, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return 0, fmt.Errorf("customer not found for tenant %s", tenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return 0, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return 0, nil
	}
	
	snapshots, err := s.store.GetUsageSnapshots(ctx, subscription.ID, subscription.CurrentPeriodStart, subscription.CurrentPeriodEnd)
	if err != nil {
		return 0, fmt.Errorf("failed to get usage snapshots: %w", err)
	}
	
	var totalUsage float64
	for _, snapshot := range snapshots {
		if snapshot.FeatureID == featureID {
			totalUsage += snapshot.UsageValue
		}
	}
	
	return totalUsage, nil
}

func (s *Service) GetUsageHistory(ctx context.Context, tenantID string, featureID *uuid.UUID, months int) ([]types.UsageSnapshot, error) {
	customer, err := s.store.GetCustomerByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return nil, fmt.Errorf("customer not found for tenant %s", tenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return []types.UsageSnapshot{}, nil
	}
	
	endDate := time.Now()
	startDate := endDate.AddDate(0, -months, 0)
	
	snapshots, err := s.store.GetUsageSnapshots(ctx, subscription.ID, startDate, endDate)
	if err != nil {
		return nil, fmt.Errorf("failed to get usage snapshots: %w", err)
	}
	
	if featureID != nil {
		var filtered []types.UsageSnapshot
		for _, snapshot := range snapshots {
			if snapshot.FeatureID == *featureID {
				filtered = append(filtered, snapshot)
			}
		}
		return filtered, nil
	}
	
	return snapshots, nil
}

func (s *Service) GetAggregatedUsage(ctx context.Context, tenantID string, featureID uuid.UUID, periodStart, periodEnd time.Time) (*types.MetricUsage, error) {
	customer, err := s.store.GetCustomerByTenant(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return nil, fmt.Errorf("customer not found for tenant %s", tenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return &types.MetricUsage{
			UsageValue:    0,
			BillableValue: 0,
		}, nil
	}
	
	snapshots, err := s.store.GetUsageSnapshots(ctx, subscription.ID, periodStart, periodEnd)
	if err != nil {
		return nil, fmt.Errorf("failed to get usage snapshots: %w", err)
	}
	
	var totalUsage, totalBillable float64
	var metricInfo *types.Metric
	
	for _, snapshot := range snapshots {
		if snapshot.FeatureID == featureID {
			totalUsage += snapshot.UsageValue
			totalBillable += snapshot.BillableValue
			
			if metricInfo == nil {
				metricInfo, err = s.store.GetMetric(ctx, snapshot.MetricID)
				if err != nil {
					return nil, fmt.Errorf("failed to get metric: %w", err)
				}
			}
		}
	}
	
	result := &types.MetricUsage{
		UsageValue:    totalUsage,
		BillableValue: totalBillable,
	}
	
	if metricInfo != nil {
		result.MetricID = metricInfo.ID
		result.MetricName = metricInfo.Name
		result.Unit = metricInfo.Unit
	}
	
	entitlement, err := s.store.GetEntitlement(ctx, subscription.ID, featureID)
	if err == nil && entitlement != nil {
		result.QuotaLimit = entitlement.QuotaLimit
		result.QuotaUsed = entitlement.QuotaUsed
	}
	
	return result, nil
}