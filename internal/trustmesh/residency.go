package trustmesh

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

// ResidencyService manages data residency and region pinning
type ResidencyService struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// ResidencyEvaluation represents the result of residency evaluation
type ResidencyEvaluation struct {
	Allowed       bool     `json:"allowed"`
	TargetRegion  string   `json:"target_region"`
	BlockedReason *string  `json:"blocked_reason,omitempty"`
	PolicyID      string   `json:"policy_id"`
}

// NewResidencyService creates a new residency service
func NewResidencyService(db *pgxpool.Pool, logger *slog.Logger) *ResidencyService {
	return &ResidencyService{
		db:     db,
		logger: logger.With("component", "residency"),
	}
}

// CreatePolicy creates a new residency policy
func (rs *ResidencyService) CreatePolicy(ctx context.Context, policy *ResidencyPolicy) error {
	if policy.PolicyID == "" {
		policy.PolicyID = ulid.Make().String()
	}

	query := `
		INSERT INTO residency_policies (
			policy_id, tenant_id, name, allowed_regions, blocked_regions,
			default_region, endpoint_ids, event_types, pin_to_region, enabled
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING created_at, updated_at`

	err := rs.db.QueryRow(ctx, query,
		policy.PolicyID, policy.TenantID, policy.Name,
		policy.AllowedRegions, policy.BlockedRegions, policy.DefaultRegion,
		policy.EndpointIDs, policy.EventTypes, policy.PinToRegion,
		policy.Enabled,
	).Scan(&policy.CreatedAt, &policy.UpdatedAt)

	if err != nil {
		return errors.Wrap(err, "failed to create residency policy")
	}

	rs.logger.Info("created residency policy",
		"policy_id", policy.PolicyID,
		"tenant_id", policy.TenantID,
		"name", policy.Name,
		"default_region", policy.DefaultRegion)

	return nil
}

// EvaluateResidency evaluates residency requirements for a delivery
func (rs *ResidencyService) EvaluateResidency(ctx context.Context, tenantID, endpointID, eventType, sourceRegion string) (*ResidencyEvaluation, error) {
	// Get applicable policies
	policies, err := rs.getApplicablePolicies(ctx, tenantID, endpointID, eventType)
	if err != nil {
		return nil, err
	}

	// If no policies, allow with source region
	if len(policies) == 0 {
		return &ResidencyEvaluation{
			Allowed:      true,
			TargetRegion: sourceRegion,
		}, nil
	}

	// Use the first applicable policy (most specific)
	policy := policies[0]

	// Check if source region is blocked
	if rs.isRegionBlocked(sourceRegion, policy.BlockedRegions) {
		reason := fmt.Sprintf("region %s is blocked by policy %s", sourceRegion, policy.Name)
		return &ResidencyEvaluation{
			Allowed:       false,
			TargetRegion:  policy.DefaultRegion,
			BlockedReason: &reason,
			PolicyID:      policy.PolicyID,
		}, nil
	}

	// Check if source region is in allowed list
	if !rs.isRegionAllowed(sourceRegion, policy.AllowedRegions) {
		reason := fmt.Sprintf("region %s not in allowed list for policy %s", sourceRegion, policy.Name)
		return &ResidencyEvaluation{
			Allowed:       false,
			TargetRegion:  policy.DefaultRegion,
			BlockedReason: &reason,
			PolicyID:      policy.PolicyID,
		}, nil
	}

	// Determine target region
	targetRegion := sourceRegion
	if policy.PinToRegion {
		targetRegion = policy.DefaultRegion
	}

	rs.logger.Debug("evaluated residency policy",
		"tenant_id", tenantID,
		"endpoint_id", endpointID,
		"source_region", sourceRegion,
		"target_region", targetRegion,
		"policy_id", policy.PolicyID)

	return &ResidencyEvaluation{
		Allowed:      true,
		TargetRegion: targetRegion,
		PolicyID:     policy.PolicyID,
	}, nil
}

// GetRegionFromIP determines the region from an IP address
func (rs *ResidencyService) GetRegionFromIP(ipAddr string) string {
	// Parse IP address
	ip := net.ParseIP(ipAddr)
	if ip == nil {
		return "unknown"
	}

	// Simple IP-to-region mapping (in production, use a proper GeoIP service)
	// This is a placeholder implementation
	if ip.IsPrivate() || ip.IsLoopback() {
		return "local"
	}

	// Default mapping based on IP ranges (highly simplified)
	// In production, integrate with services like MaxMind GeoIP2
	ipStr := ip.String()
	if strings.HasPrefix(ipStr, "192.168.") || strings.HasPrefix(ipStr, "10.") {
		return "local"
	}

	// Fallback to a default region
	return "us-east-1"
}

// GetRegionFromRequest extracts region from HTTP request headers
func (rs *ResidencyService) GetRegionFromRequest(headers map[string]string) string {
	// Check common cloud provider region headers
	if region := headers["x-goog-region"]; region != "" {
		return region
	}
	if region := headers["x-aws-region"]; region != "" {
		return region
	}
	if region := headers["x-azure-region"]; region != "" {
		return region
	}
	if region := headers["x-region"]; region != "" {
		return region
	}

	// Check CloudFlare headers
	if region := headers["cf-ray"]; region != "" {
		// Extract region from CloudFlare ray header
		parts := strings.Split(region, "-")
		if len(parts) > 1 {
			return rs.mapCloudFlareRegion(parts[1])
		}
	}

	// Check client IP header
	if clientIP := headers["x-forwarded-for"]; clientIP != "" {
		// Use the first IP in the chain
		ips := strings.Split(clientIP, ",")
		if len(ips) > 0 {
			return rs.GetRegionFromIP(strings.TrimSpace(ips[0]))
		}
	}

	return "unknown"
}

// ValidateRegionAccess validates if a region is accessible for a tenant
func (rs *ResidencyService) ValidateRegionAccess(ctx context.Context, tenantID, region string) error {
	query := `
		SELECT COUNT(*)
		FROM residency_policies
		WHERE tenant_id = $1
		  AND enabled = true
		  AND (
		      ($2 = ANY(blocked_regions))
		      OR
		      (allowed_regions IS NOT NULL AND NOT ($2 = ANY(allowed_regions)))
		  )`

	var blockingPolicies int
	err := rs.db.QueryRow(ctx, query, tenantID, region).Scan(&blockingPolicies)
	if err != nil {
		return errors.Wrap(err, "failed to validate region access")
	}

	if blockingPolicies > 0 {
		return fmt.Errorf("region %s is blocked by residency policy for tenant %s", region, tenantID)
	}

	return nil
}

// Helper methods

func (rs *ResidencyService) getApplicablePolicies(ctx context.Context, tenantID, endpointID, eventType string) ([]*ResidencyPolicy, error) {
	query := `
		SELECT policy_id, tenant_id, name, allowed_regions, blocked_regions,
		       default_region, endpoint_ids, event_types, pin_to_region,
		       enabled, created_at, updated_at
		FROM residency_policies
		WHERE tenant_id = $1
		  AND enabled = true
		  AND (endpoint_ids IS NULL OR $2 = ANY(endpoint_ids))
		  AND (event_types IS NULL OR $3 = ANY(event_types))
		ORDER BY
		  CASE WHEN endpoint_ids IS NOT NULL THEN 1 ELSE 2 END,
		  CASE WHEN event_types IS NOT NULL THEN 1 ELSE 2 END`

	rows, err := rs.db.Query(ctx, query, tenantID, endpointID, eventType)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get applicable policies")
	}
	defer rows.Close()

	var policies []*ResidencyPolicy
	for rows.Next() {
		var policy ResidencyPolicy

		err := rows.Scan(
			&policy.PolicyID, &policy.TenantID, &policy.Name,
			&policy.AllowedRegions, &policy.BlockedRegions,
			&policy.DefaultRegion, &policy.EndpointIDs,
			&policy.EventTypes, &policy.PinToRegion,
			&policy.Enabled, &policy.CreatedAt, &policy.UpdatedAt,
		)

		if err != nil {
			return nil, errors.Wrap(err, "failed to scan policy")
		}

		policies = append(policies, &policy)
	}

	return policies, nil
}

func (rs *ResidencyService) isRegionBlocked(region string, blockedRegions []string) bool {
	for _, blocked := range blockedRegions {
		if region == blocked {
			return true
		}
	}
	return false
}

func (rs *ResidencyService) isRegionAllowed(region string, allowedRegions []string) bool {
	if len(allowedRegions) == 0 {
		return true // No restrictions if no allowed regions specified
	}

	for _, allowed := range allowedRegions {
		if region == allowed {
			return true
		}
	}
	return false
}

// mapCloudFlareRegion maps CloudFlare data center codes to regions
func (rs *ResidencyService) mapCloudFlareRegion(cfCode string) string {
	// Simplified mapping - in production, use complete CF data center list
	mapping := map[string]string{
		"IAD": "us-east-1",    // Washington DC
		"DFW": "us-south-1",   // Dallas
		"LAX": "us-west-1",    // Los Angeles
		"SJC": "us-west-1",    // San Jose
		"SEA": "us-west-2",    // Seattle
		"LHR": "eu-west-2",    // London
		"FRA": "eu-central-1",  // Frankfurt
		"CDG": "eu-west-3",    // Paris
		"AMS": "eu-west-1",    // Amsterdam
		"NRT": "ap-northeast-1", // Tokyo
		"ICN": "ap-northeast-2", // Seoul
		"SIN": "ap-southeast-1", // Singapore
		"SYD": "ap-southeast-2", // Sydney
	}

	if region, exists := mapping[strings.ToUpper(cfCode)]; exists {
		return region
	}

	return "unknown"
}