package trustmesh

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

// EgressController manages outbound traffic control
type EgressController struct {
	db     *pgxpool.Pool
	logger *slog.Logger
	client *http.Client
}

// EgressEvaluationResult represents the result of egress evaluation
type EgressEvaluationResult struct {
	Allowed      bool                `json:"allowed"`
	Action       string              `json:"action"`
	RuleID       string              `json:"rule_id"`
	Reason       string              `json:"reason"`
	RequireMTLS  bool                `json:"require_mtls"`
	TLSConfig    *tls.Config         `json:"-"`
	Transport    *http.RoundTripper  `json:"-"`
}

// NewEgressController creates a new egress controller
func NewEgressController(db *pgxpool.Pool, logger *slog.Logger) *EgressController {
	return &EgressController{
		db:     db,
		logger: logger.With("component", "egress-controller"),
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

// CreateRule creates a new egress control rule
func (ec *EgressController) CreateRule(ctx context.Context, rule *EgressControlRule) error {
	if rule.RuleID == "" {
		rule.RuleID = ulid.Make().String()
	}

	query := `
		INSERT INTO egress_control_rules (
			rule_id, tenant_id, name, description, endpoint_ids,
			destinations, ip_allowlist, ip_blocklist, require_mtls,
			client_cert_pem, client_key_pem, ca_cert_pem,
			action, priority, enabled
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		RETURNING created_at, updated_at`

	err := ec.db.QueryRow(ctx, query,
		rule.RuleID, rule.TenantID, rule.Name, rule.Description,
		rule.EndpointIDs, rule.Destinations, rule.IPAllowlist,
		rule.IPBlocklist, rule.RequireMTLS, rule.ClientCertPEM,
		rule.ClientKeyPEM, rule.CACertPEM, rule.Action,
		rule.Priority, rule.Enabled,
	).Scan(&rule.CreatedAt, &rule.UpdatedAt)

	if err != nil {
		return errors.Wrap(err, "failed to create egress control rule")
	}

	ec.logger.Info("created egress control rule",
		"rule_id", rule.RuleID,
		"tenant_id", rule.TenantID,
		"name", rule.Name,
		"action", rule.Action)

	return nil
}

// EvaluateEgress evaluates egress rules for an outbound request
func (ec *EgressController) EvaluateEgress(ctx context.Context, tenantID, endpointID, destinationURL string) (*EgressEvaluationResult, error) {
	// Parse destination URL
	parsedURL, err := url.Parse(destinationURL)
	if err != nil {
		return &EgressEvaluationResult{
			Allowed: false,
			Reason:  fmt.Sprintf("invalid URL: %v", err),
		}, nil
	}

	// Get applicable rules
	rules, err := ec.getApplicableRules(ctx, tenantID, endpointID)
	if err != nil {
		return nil, err
	}

	// If no rules, default allow
	if len(rules) == 0 {
		return &EgressEvaluationResult{
			Allowed: true,
			Action:  "allow",
			Reason:  "no matching rules, default allow",
		}, nil
	}

	// Evaluate rules in priority order
	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}

		// Check destination patterns
		if !ec.matchesDestination(parsedURL.Host, rule.Destinations) {
			continue
		}

		// Check IP allowlist/blocklist
		ipResult := ec.evaluateIPRules(parsedURL.Host, rule.IPAllowlist, rule.IPBlocklist)
		if !ipResult.allowed {
			EgressEvaluations.WithLabelValues(tenantID, rule.RuleID, "deny").Inc()
			return &EgressEvaluationResult{
				Allowed: false,
				Action:  "deny",
				RuleID:  rule.RuleID,
				Reason:  ipResult.reason,
			}, nil
		}

		// Apply rule action
		switch rule.Action {
		case "deny":
			EgressEvaluations.WithLabelValues(tenantID, rule.RuleID, "deny").Inc()
			return &EgressEvaluationResult{
				Allowed: false,
				Action:  "deny",
				RuleID:  rule.RuleID,
				Reason:  fmt.Sprintf("denied by rule: %s", rule.Name),
			}, nil

		case "allow":
			result := &EgressEvaluationResult{
				Allowed:     true,
				Action:      "allow",
				RuleID:      rule.RuleID,
				Reason:      fmt.Sprintf("allowed by rule: %s", rule.Name),
				RequireMTLS: rule.RequireMTLS,
			}

			// Configure mTLS if required
			if rule.RequireMTLS {
				tlsConfig, transport, err := ec.configureMTLS(rule)
				if err != nil {
					ec.logger.Error("failed to configure mTLS", "error", err, "rule_id", rule.RuleID)
					return &EgressEvaluationResult{
						Allowed: false,
						Action:  "deny",
						RuleID:  rule.RuleID,
						Reason:  "mTLS configuration failed",
					}, nil
				}
				result.TLSConfig = tlsConfig
				result.Transport = transport
			}

			EgressEvaluations.WithLabelValues(tenantID, rule.RuleID, "allow").Inc()
			return result, nil

		case "inspect":
			// For now, treat inspect as allow with logging
			ec.logger.Info("egress inspection",
				"tenant_id", tenantID,
				"endpoint_id", endpointID,
				"destination", destinationURL,
				"rule_id", rule.RuleID)

			EgressEvaluations.WithLabelValues(tenantID, rule.RuleID, "inspect").Inc()
			return &EgressEvaluationResult{
				Allowed: true,
				Action:  "inspect",
				RuleID:  rule.RuleID,
				Reason:  fmt.Sprintf("inspected by rule: %s", rule.Name),
			}, nil
		}
	}

	// No matching rules, default allow
	return &EgressEvaluationResult{
		Allowed: true,
		Action:  "allow",
		Reason:  "no matching rules, default allow",
	}, nil
}

// CreateMTLSClient creates an HTTP client with mTLS configuration
func (ec *EgressController) CreateMTLSClient(ctx context.Context, tenantID, endpointID, destinationURL string) (*http.Client, error) {
	evaluation, err := ec.EvaluateEgress(ctx, tenantID, endpointID, destinationURL)
	if err != nil {
		return nil, err
	}

	if !evaluation.Allowed {
		return nil, fmt.Errorf("egress denied: %s", evaluation.Reason)
	}

	// Create client with custom transport if mTLS is configured
	client := &http.Client{
		Timeout: 30 * time.Second,
	}

	if evaluation.Transport != nil {
		client.Transport = *evaluation.Transport
		MTLSConnections.WithLabelValues(tenantID, "configured").Inc()
	}

	return client, nil
}

// Helper methods

type ipEvaluationResult struct {
	allowed bool
	reason  string
}

func (ec *EgressController) getApplicableRules(ctx context.Context, tenantID, endpointID string) ([]*EgressControlRule, error) {
	query := `
		SELECT rule_id, tenant_id, name, description, endpoint_ids,
		       destinations, ip_allowlist, ip_blocklist, require_mtls,
		       client_cert_pem, client_key_pem, ca_cert_pem,
		       action, priority, enabled, created_at, updated_at
		FROM egress_control_rules
		WHERE tenant_id = $1
		  AND enabled = true
		  AND (endpoint_ids IS NULL OR $2 = ANY(endpoint_ids))
		ORDER BY priority DESC, created_at ASC`

	rows, err := ec.db.Query(ctx, query, tenantID, endpointID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get applicable egress rules")
	}
	defer rows.Close()

	var rules []*EgressControlRule
	for rows.Next() {
		var rule EgressControlRule

		err := rows.Scan(
			&rule.RuleID, &rule.TenantID, &rule.Name, &rule.Description,
			&rule.EndpointIDs, &rule.Destinations, &rule.IPAllowlist,
			&rule.IPBlocklist, &rule.RequireMTLS, &rule.ClientCertPEM,
			&rule.ClientKeyPEM, &rule.CACertPEM, &rule.Action,
			&rule.Priority, &rule.Enabled, &rule.CreatedAt, &rule.UpdatedAt,
		)

		if err != nil {
			return nil, errors.Wrap(err, "failed to scan egress rule")
		}

		rules = append(rules, &rule)
	}

	return rules, nil
}

func (ec *EgressController) matchesDestination(host string, patterns []string) bool {
	if len(patterns) == 0 {
		return true // No restrictions
	}

	for _, pattern := range patterns {
		// Support wildcard matching
		if pattern == "*" {
			return true
		}

		// Exact match
		if host == pattern {
			return true
		}

		// Wildcard subdomain match (*.example.com)
		if strings.HasPrefix(pattern, "*.") {
			domain := strings.TrimPrefix(pattern, "*.")
			if host == domain || strings.HasSuffix(host, "."+domain) {
				return true
			}
		}

		// Regex match (if pattern starts with regex:)
		if strings.HasPrefix(pattern, "regex:") {
			regexPattern := strings.TrimPrefix(pattern, "regex:")
			if regex, err := regexp.Compile(regexPattern); err == nil {
				if regex.MatchString(host) {
					return true
				}
			}
		}
	}

	return false
}

func (ec *EgressController) evaluateIPRules(host string, allowlist, blocklist []net.IP) ipEvaluationResult {
	// Resolve host to IP if possible
	ips, err := net.LookupIP(host)
	if err != nil {
		// If we can't resolve, allow based on hostname patterns only
		return ipEvaluationResult{allowed: true, reason: "hostname resolution failed, allowing"}
	}

	// Check against blocklist first
	for _, hostIP := range ips {
		for _, blocked := range blocklist {
			if hostIP.Equal(blocked) {
				return ipEvaluationResult{
					allowed: false,
					reason:  fmt.Sprintf("IP %s is blocklisted", hostIP.String()),
				}
			}
		}
	}

	// If allowlist is specified, check if IP is allowed
	if len(allowlist) > 0 {
		for _, hostIP := range ips {
			for _, allowed := range allowlist {
				if hostIP.Equal(allowed) {
					return ipEvaluationResult{allowed: true, reason: "IP is allowlisted"}
				}
			}
		}
		// Not in allowlist
		return ipEvaluationResult{
			allowed: false,
			reason:  "IP not in allowlist",
		}
	}

	// No allowlist restriction, and not blocklisted
	return ipEvaluationResult{allowed: true, reason: "IP allowed"}
}

func (ec *EgressController) configureMTLS(rule *EgressControlRule) (*tls.Config, *http.RoundTripper, error) {
	if rule.ClientCertPEM == "" || rule.ClientKeyPEM == "" {
		return nil, nil, errors.New("mTLS required but no client certificate configured")
	}

	// Load client certificate
	cert, err := tls.X509KeyPair([]byte(rule.ClientCertPEM), []byte(rule.ClientKeyPEM))
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to load client certificate")
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS12,
	}

	// Load CA certificate if provided
	if rule.CACertPEM != "" {
		caCertPool := x509.NewCertPool()
		if !caCertPool.AppendCertsFromPEM([]byte(rule.CACertPEM)) {
			return nil, nil, errors.New("failed to parse CA certificate")
		}
		tlsConfig.RootCAs = caCertPool
	}

	// Create custom transport
	transport := &http.Transport{
		TLSClientConfig: tlsConfig,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	var roundTripper http.RoundTripper = transport
	return tlsConfig, &roundTripper, nil
}

// ValidateDestination performs basic validation of a destination URL
func (ec *EgressController) ValidateDestination(destinationURL string) error {
	parsedURL, err := url.Parse(destinationURL)
	if err != nil {
		return fmt.Errorf("invalid URL: %v", err)
	}

	// Check scheme
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return fmt.Errorf("unsupported scheme: %s", parsedURL.Scheme)
	}

	// Check for localhost/private IP restrictions in production
	if parsedURL.Host == "localhost" || strings.HasPrefix(parsedURL.Host, "127.") {
		return fmt.Errorf("localhost destinations not allowed")
	}

	return nil
}

// TestRule tests an egress rule against a sample destination
func (ec *EgressController) TestRule(ctx context.Context, rule *EgressControlRule, testDestination string) (*EgressEvaluationResult, error) {
	// Temporarily create the rule for testing (don't persist)
	testRules := []*EgressControlRule{rule}

	// Parse destination
	parsedURL, err := url.Parse(testDestination)
	if err != nil {
		return &EgressEvaluationResult{
			Allowed: false,
			Reason:  fmt.Sprintf("invalid URL: %v", err),
		}, nil
	}

	// Check destination match
	if !ec.matchesDestination(parsedURL.Host, rule.Destinations) {
		return &EgressEvaluationResult{
			Allowed: false,
			Reason:  "destination does not match rule patterns",
		}, nil
	}

	// Check IP rules
	ipResult := ec.evaluateIPRules(parsedURL.Host, rule.IPAllowlist, rule.IPBlocklist)
	if !ipResult.allowed {
		return &EgressEvaluationResult{
			Allowed: false,
			Reason:  ipResult.reason,
		}, nil
	}

	// Return result based on rule action
	return &EgressEvaluationResult{
		Allowed:     rule.Action == "allow" || rule.Action == "inspect",
		Action:      rule.Action,
		RuleID:      rule.RuleID,
		Reason:      fmt.Sprintf("test result: %s", rule.Action),
		RequireMTLS: rule.RequireMTLS,
	}, nil
}