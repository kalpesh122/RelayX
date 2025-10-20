package entitlement

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	
	"github.com/RelayX/Backend/pkg/rev/store"
	"github.com/RelayX/Backend/pkg/rev/types"
)

type Service struct {
	store *store.Store
	redis *redis.Client
}

func New(store *store.Store, redis *redis.Client) *Service {
	return &Service{
		store: store,
		redis: redis,
	}
}

func (s *Service) CheckEntitlement(ctx context.Context, req types.EntitlementCheckRequest) (*types.EntitlementCheckResponse, error) {
	cacheKey := fmt.Sprintf("entitlement:%s:%s", req.TenantID, req.FeatureID)
	
	if cached, err := s.getCachedEntitlement(ctx, cacheKey); err == nil && cached != nil {
		return cached, nil
	}
	
	customer, err := s.store.GetCustomerByTenant(ctx, req.TenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return &types.EntitlementCheckResponse{
			Allowed: false,
			Status:  types.EntitlementHardCap,
		}, nil
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return &types.EntitlementCheckResponse{
			Allowed: false,
			Status:  types.EntitlementHardCap,
		}, nil
	}
	
	feature, err := s.store.GetFeature(ctx, req.FeatureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get feature: %w", err)
	}
	if feature == nil {
		return &types.EntitlementCheckResponse{
			Allowed: false,
			Status:  types.EntitlementHardCap,
		}, nil
	}
	
	entitlement, err := s.store.GetEntitlement(ctx, subscription.ID, req.FeatureID)
	if err != nil {
		return nil, fmt.Errorf("failed to get entitlement: %w", err)
	}
	
	if entitlement == nil {
		if feature.FeatureType == types.FeatureBoolean {
			return &types.EntitlementCheckResponse{
				Allowed: true,
				Status:  types.EntitlementActive,
			}, nil
		}
		return &types.EntitlementCheckResponse{
			Allowed: false,
			Status:  types.EntitlementHardCap,
		}, nil
	}
	
	if s.needsReset(entitlement) {
		if err := s.resetEntitlement(ctx, entitlement); err != nil {
			return nil, fmt.Errorf("failed to reset entitlement: %w", err)
		}
		
		entitlement.QuotaUsed = 0
		entitlement.Status = types.EntitlementActive
		entitlement.LastReset = &subscription.CurrentPeriodStart
	}
	
	response := &types.EntitlementCheckResponse{
		Status:     entitlement.Status,
		QuotaUsed:  entitlement.QuotaUsed,
		QuotaLimit: entitlement.QuotaLimit,
	}
	
	if entitlement.QuotaLimit != nil {
		remaining := *entitlement.QuotaLimit - entitlement.QuotaUsed
		response.QuotaRemaining = &remaining
		
		nextReset := s.getNextResetTime(entitlement, subscription)
		if nextReset != nil {
			response.ResetAt = nextReset
		}
	}
	
	switch feature.FeatureType {
	case types.FeatureBoolean:
		response.Allowed = entitlement.Status == types.EntitlementActive
		
	case types.FeatureQuota:
		if entitlement.QuotaLimit == nil {
			response.Allowed = true
		} else {
			proposedUsage := entitlement.QuotaUsed
			if req.Usage != nil {
				proposedUsage += int(*req.Usage)
			} else {
				proposedUsage += 1
			}
			
			response.Allowed = proposedUsage <= *entitlement.QuotaLimit
			
			if !response.Allowed {
				response.Status = types.EntitlementHardCap
				warningMsg := fmt.Sprintf("Quota exceeded. Limit: %d, Current usage: %d", 
					*entitlement.QuotaLimit, entitlement.QuotaUsed)
				response.WarningMessage = &warningMsg
			} else if entitlement.SoftLimitThreshold != nil {
				softLimit := int(float64(*entitlement.QuotaLimit) * (*entitlement.SoftLimitThreshold))
				if proposedUsage >= softLimit {
					response.Status = types.EntitlementWarn
					warningMsg := fmt.Sprintf("Approaching quota limit. Limit: %d, Current usage: %d", 
						*entitlement.QuotaLimit, entitlement.QuotaUsed)
					response.WarningMessage = &warningMsg
				}
			}
		}
		
	case types.FeatureUsage:
		response.Allowed = entitlement.Status != types.EntitlementHardCap
		
		if entitlement.Status == types.EntitlementWarn {
			warningMsg := "Usage warning threshold reached"
			response.WarningMessage = &warningMsg
		}
	}
	
	s.cacheEntitlement(ctx, cacheKey, response, 1*time.Minute)
	
	return response, nil
}

func (s *Service) UpdateUsage(ctx context.Context, tenantID string, featureID uuid.UUID, usage float64) error {
	customer, err := s.store.GetCustomerByTenant(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return fmt.Errorf("customer not found for tenant %s", tenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return fmt.Errorf("no active subscription for customer %s", customer.ID)
	}
	
	entitlement, err := s.store.GetEntitlement(ctx, subscription.ID, featureID)
	if err != nil {
		return fmt.Errorf("failed to get entitlement: %w", err)
	}
	if entitlement == nil {
		return fmt.Errorf("entitlement not found for feature %s", featureID)
	}
	
	newUsage := entitlement.QuotaUsed + int(usage)
	newStatus := s.calculateStatus(entitlement, newUsage)
	
	if err := s.store.UpdateEntitlementUsage(ctx, entitlement.ID, newUsage, newStatus); err != nil {
		return fmt.Errorf("failed to update entitlement usage: %w", err)
	}
	
	cacheKey := fmt.Sprintf("entitlement:%s:%s", tenantID, featureID)
	s.redis.Del(ctx, cacheKey)
	
	return nil
}

func (s *Service) ResetEntitlements(ctx context.Context, tenantID string) error {
	customer, err := s.store.GetCustomerByTenant(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("failed to get customer: %w", err)
	}
	if customer == nil {
		return fmt.Errorf("customer not found for tenant %s", tenantID)
	}
	
	subscription, err := s.store.GetActiveSubscription(ctx, customer.ID)
	if err != nil {
		return fmt.Errorf("failed to get subscription: %w", err)
	}
	if subscription == nil {
		return nil
	}
	
	pattern := fmt.Sprintf("entitlement:%s:*", tenantID)
	keys, err := s.redis.Keys(ctx, pattern).Result()
	if err == nil {
		if len(keys) > 0 {
			s.redis.Del(ctx, keys...)
		}
	}
	
	return nil
}

func (s *Service) needsReset(entitlement *types.Entitlement) bool {
	if entitlement.ResetPeriod == nil || *entitlement.ResetPeriod == "never" {
		return false
	}
	
	if entitlement.LastReset == nil {
		return true
	}
	
	now := time.Now()
	lastReset := *entitlement.LastReset
	
	switch *entitlement.ResetPeriod {
	case "daily":
		return now.Sub(lastReset) >= 24*time.Hour
	case "weekly":
		return now.Sub(lastReset) >= 7*24*time.Hour
	case "monthly":
		return now.Month() != lastReset.Month() || now.Year() != lastReset.Year()
	case "yearly":
		return now.Year() != lastReset.Year()
	default:
		return false
	}
}

func (s *Service) resetEntitlement(ctx context.Context, entitlement *types.Entitlement) error {
	now := time.Now()
	return s.store.UpdateEntitlementUsage(ctx, entitlement.ID, 0, types.EntitlementActive)
}

func (s *Service) getNextResetTime(entitlement *types.Entitlement, subscription *types.Subscription) *time.Time {
	if entitlement.ResetPeriod == nil || *entitlement.ResetPeriod == "never" {
		return nil
	}
	
	baseTime := subscription.CurrentPeriodStart
	if entitlement.LastReset != nil {
		baseTime = *entitlement.LastReset
	}
	
	var nextReset time.Time
	switch *entitlement.ResetPeriod {
	case "daily":
		nextReset = baseTime.AddDate(0, 0, 1)
	case "weekly":
		nextReset = baseTime.AddDate(0, 0, 7)
	case "monthly":
		nextReset = baseTime.AddDate(0, 1, 0)
	case "yearly":
		nextReset = baseTime.AddDate(1, 0, 0)
	default:
		return nil
	}
	
	return &nextReset
}

func (s *Service) calculateStatus(entitlement *types.Entitlement, newUsage int) types.EntitlementStatus {
	if entitlement.QuotaLimit == nil {
		return types.EntitlementActive
	}
	
	if newUsage >= *entitlement.QuotaLimit {
		return types.EntitlementHardCap
	}
	
	if entitlement.SoftLimitThreshold != nil {
		softLimit := int(float64(*entitlement.QuotaLimit) * (*entitlement.SoftLimitThreshold))
		if newUsage >= softLimit {
			return types.EntitlementWarn
		}
	}
	
	return types.EntitlementActive
}

func (s *Service) getCachedEntitlement(ctx context.Context, key string) (*types.EntitlementCheckResponse, error) {
	data, err := s.redis.Get(ctx, key).Result()
	if err != nil {
		return nil, err
	}
	
	var response types.EntitlementCheckResponse
	if err := json.Unmarshal([]byte(data), &response); err != nil {
		return nil, err
	}
	
	return &response, nil
}

func (s *Service) cacheEntitlement(ctx context.Context, key string, response *types.EntitlementCheckResponse, ttl time.Duration) {
	data, err := json.Marshal(response)
	if err != nil {
		return
	}
	
	s.redis.Set(ctx, key, data, ttl)
}

