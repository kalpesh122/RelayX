package trustmesh

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

// PolicyEngine manages DLP policies and enforcement
type PolicyEngine struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// PolicyEvaluationResult represents the result of policy evaluation
type PolicyEvaluationResult struct {
	Allow       bool                `json:"allow"`
	Violations  []PolicyViolation   `json:"violations"`
	Actions     []PolicyAction      `json:"actions"`
	Transformed *TransformedPayload `json:"transformed,omitempty"`
}

// PolicyViolation represents a policy violation
type PolicyViolation struct {
	PolicyID    string `json:"policy_id"`
	PolicyName  string `json:"policy_name"`
	Violation   string `json:"violation"`
	Field       string `json:"field"`
	Value       string `json:"value,omitempty"`
	Severity    string `json:"severity"`
}

// TransformedPayload represents payload after DLP transformations
type TransformedPayload struct {
	Payload []byte            `json:"payload"`
	Headers map[string]string `json:"headers"`
}

// PIIDetector interface for PII detection
type PIIDetector interface {
	DetectPII(text string) []PIIMatch
}

// PIIMatch represents a detected PII instance
type PIIMatch struct {
	Type  string `json:"type"`  // ssn, credit_card, email, etc.
	Value string `json:"value"` // detected value
	Start int    `json:"start"` // start position
	End   int    `json:"end"`   // end position
}

// NewPolicyEngine creates a new policy engine
func NewPolicyEngine(db *pgxpool.Pool, logger *slog.Logger) *PolicyEngine {
	return &PolicyEngine{
		db:     db,
		logger: logger.With("component", "policy-engine"),
	}
}

// CreatePolicy creates a new DLP policy
func (pe *PolicyEngine) CreatePolicy(ctx context.Context, policy *DLPPolicy) error {
	if policy.PolicyID == "" {
		policy.PolicyID = ulid.Make().String()
	}

	conditionsJSON, err := json.Marshal(policy.Conditions)
	if err != nil {
		return errors.Wrap(err, "failed to marshal conditions")
	}

	actionsJSON, err := json.Marshal(policy.Actions)
	if err != nil {
		return errors.Wrap(err, "failed to marshal actions")
	}

	query := `
		INSERT INTO dlp_policies (
			policy_id, tenant_id, name, description, enabled, priority,
			conditions_json, actions_json, endpoint_ids, event_types, regions
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING created_at, updated_at`

	err = pe.db.QueryRow(ctx, query,
		policy.PolicyID, policy.TenantID, policy.Name, policy.Description,
		policy.Enabled, policy.Priority, conditionsJSON, actionsJSON,
		policy.EndpointIDs, policy.EventTypes, policy.Regions,
	).Scan(&policy.CreatedAt, &policy.UpdatedAt)

	if err != nil {
		return errors.Wrap(err, "failed to create DLP policy")
	}

	pe.logger.Info("created DLP policy",
		"policy_id", policy.PolicyID,
		"tenant_id", policy.TenantID,
		"name", policy.Name)

	return nil
}

// EvaluatePayload evaluates a payload against DLP policies
func (pe *PolicyEngine) EvaluatePayload(ctx context.Context, tenantID, endpointID, eventType, region string, payload []byte, headers map[string]string) (*PolicyEvaluationResult, error) {
	// Get applicable policies
	policies, err := pe.getApplicablePolicies(ctx, tenantID, endpointID, eventType, region)
	if err != nil {
		return nil, err
	}

	result := &PolicyEvaluationResult{
		Allow:      true,
		Violations: []PolicyViolation{},
		Actions:    []PolicyAction{},
	}

	payloadStr := string(payload)
	transformed := false
	transformedPayload := payload
	transformedHeaders := headers

	// Evaluate each policy in priority order
	for _, policy := range policies {
		if !policy.Enabled {
			continue
		}

		// Check each condition
		for _, condition := range policy.Conditions {
			violation := pe.evaluateCondition(condition, payloadStr, headers)
			if violation != nil {
				violation.PolicyID = policy.PolicyID
				violation.PolicyName = policy.Name
				result.Violations = append(result.Violations, *violation)

				// Execute actions for this violation
				for _, action := range policy.Actions {
					result.Actions = append(result.Actions, action)

					switch action.Type {
					case "block":
						result.Allow = false
					case "quarantine":
						result.Allow = false
					case "redact":
						transformedPayload, transformed = pe.redactPayload(transformedPayload, condition)
					case "transform":
						transformedPayload, transformed = pe.transformPayload(transformedPayload, action)
					}
				}
			}
		}
	}

	// Set transformed payload if any transformations occurred
	if transformed {
		result.Transformed = &TransformedPayload{
			Payload: transformedPayload,
			Headers: transformedHeaders,
		}
	}

	pe.logger.Debug("evaluated payload against DLP policies",
		"tenant_id", tenantID,
		"endpoint_id", endpointID,
		"violations", len(result.Violations),
		"allow", result.Allow)

	return result, nil
}

// evaluateCondition checks if a condition matches
func (pe *PolicyEngine) evaluateCondition(condition DLPCondition, payload string, headers map[string]string) *PolicyViolation {
	var fieldValue string

	// Get field value based on condition field
	switch condition.Field {
	case "payload":
		fieldValue = payload
	case "headers":
		// Check all headers
		for k, v := range headers {
			fieldValue += fmt.Sprintf("%s: %s\n", k, v)
		}
	default:
		// Specific header field
		if strings.HasPrefix(condition.Field, "headers.") {
			headerName := strings.TrimPrefix(condition.Field, "headers.")
			fieldValue = headers[headerName]
		}
	}

	// Apply condition matching
	switch condition.Type {
	case "regex":
		return pe.evaluateRegexCondition(condition, fieldValue)
	case "keyword":
		return pe.evaluateKeywordCondition(condition, fieldValue)
	case "pii":
		return pe.evaluatePIICondition(condition, fieldValue)
	case "credit_card":
		return pe.evaluateCreditCardCondition(condition, fieldValue)
	case "ssn":
		return pe.evaluateSSNCondition(condition, fieldValue)
	default:
		return nil
	}
}

// evaluateRegexCondition evaluates regex-based conditions
func (pe *PolicyEngine) evaluateRegexCondition(condition DLPCondition, fieldValue string) *PolicyViolation {
	regex, err := regexp.Compile(condition.Pattern)
	if err != nil {
		pe.logger.Warn("invalid regex pattern", "pattern", condition.Pattern, "error", err)
		return nil
	}

	matches := regex.FindAllString(fieldValue, -1)
	if len(matches) > 0 {
		return &PolicyViolation{
			Violation: fmt.Sprintf("regex pattern '%s' matched", condition.Pattern),
			Field:     condition.Field,
			Value:     matches[0], // First match
			Severity:  "high",
		}
	}

	return nil
}

// evaluateKeywordCondition evaluates keyword-based conditions
func (pe *PolicyEngine) evaluateKeywordCondition(condition DLPCondition, fieldValue string) *PolicyViolation {
	switch condition.Operator {
	case "contains":
		if strings.Contains(strings.ToLower(fieldValue), strings.ToLower(condition.Pattern)) {
			return &PolicyViolation{
				Violation: fmt.Sprintf("contains keyword '%s'", condition.Pattern),
				Field:     condition.Field,
				Severity:  "medium",
			}
		}
	case "equals":
		if strings.ToLower(fieldValue) == strings.ToLower(condition.Pattern) {
			return &PolicyViolation{
				Violation: fmt.Sprintf("equals keyword '%s'", condition.Pattern),
				Field:     condition.Field,
				Severity:  "medium",
			}
		}
	}

	return nil
}

// evaluatePIICondition evaluates PII detection conditions
func (pe *PolicyEngine) evaluatePIICondition(condition DLPCondition, fieldValue string) *PolicyViolation {
	// Simple PII detection - in production, use specialized libraries
	piiPatterns := map[string]string{
		"email":       `\b[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Z|a-z]{2,}\b`,
		"phone":       `\b\d{3}[-.]?\d{3}[-.]?\d{4}\b`,
		"credit_card": `\b\d{4}[\s-]?\d{4}[\s-]?\d{4}[\s-]?\d{4}\b`,
		"ssn":         `\b\d{3}-\d{2}-\d{4}\b`,
	}

	for piiType, pattern := range piiPatterns {
		regex, err := regexp.Compile(pattern)
		if err != nil {
			continue
		}

		matches := regex.FindAllString(fieldValue, -1)
		if len(matches) > 0 {
			return &PolicyViolation{
				Violation: fmt.Sprintf("detected PII: %s", piiType),
				Field:     condition.Field,
				Value:     matches[0],
				Severity:  "high",
			}
		}
	}

	return nil
}

// evaluateCreditCardCondition evaluates credit card detection
func (pe *PolicyEngine) evaluateCreditCardCondition(condition DLPCondition, fieldValue string) *PolicyViolation {
	// Luhn algorithm check for credit cards
	ccRegex := regexp.MustCompile(`\b\d{4}[\s-]?\d{4}[\s-]?\d{4}[\s-]?\d{4}\b`)
	matches := ccRegex.FindAllString(fieldValue, -1)

	for _, match := range matches {
		// Remove spaces and dashes
		number := strings.ReplaceAll(strings.ReplaceAll(match, " ", ""), "-", "")
		if pe.validateLuhn(number) {
			return &PolicyViolation{
				Violation: "detected credit card number",
				Field:     condition.Field,
				Value:     "****-****-****-" + number[len(number)-4:], // Mask all but last 4
				Severity:  "critical",
			}
		}
	}

	return nil
}

// evaluateSSNCondition evaluates SSN detection
func (pe *PolicyEngine) evaluateSSNCondition(condition DLPCondition, fieldValue string) *PolicyViolation {
	ssnRegex := regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)
	matches := ssnRegex.FindAllString(fieldValue, -1)

	if len(matches) > 0 {
		return &PolicyViolation{
			Violation: "detected SSN",
			Field:     condition.Field,
			Value:     "***-**-" + matches[0][7:], // Mask all but last 4
			Severity:  "critical",
		}
	}

	return nil
}

// redactPayload redacts sensitive data from payload
func (pe *PolicyEngine) redactPayload(payload []byte, condition DLPCondition) ([]byte, bool) {
	payloadStr := string(payload)
	transformed := false

	// Apply redaction based on condition type
	switch condition.Type {
	case "regex":
		regex, err := regexp.Compile(condition.Pattern)
		if err == nil {
			newPayload := regex.ReplaceAllString(payloadStr, "[REDACTED]")
			if newPayload != payloadStr {
				transformed = true
				payload = []byte(newPayload)
			}
		}
	case "pii", "credit_card":
		// Redact credit cards
		ccRegex := regexp.MustCompile(`\b\d{4}[\s-]?\d{4}[\s-]?\d{4}[\s-]?\d{4}\b`)
		newPayload := ccRegex.ReplaceAllStringFunc(payloadStr, func(match string) string {
			number := strings.ReplaceAll(strings.ReplaceAll(match, " ", ""), "-", "")
			if pe.validateLuhn(number) {
				return "****-****-****-" + number[len(number)-4:]
			}
			return match
		})
		if newPayload != payloadStr {
			transformed = true
			payload = []byte(newPayload)
		}
	case "ssn":
		// Redact SSNs
		ssnRegex := regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`)
		newPayload := ssnRegex.ReplaceAllStringFunc(payloadStr, func(match string) string {
			return "***-**-" + match[7:]
		})
		if newPayload != payloadStr {
			transformed = true
			payload = []byte(newPayload)
		}
	}

	return payload, transformed
}

// transformPayload applies custom transformations
func (pe *PolicyEngine) transformPayload(payload []byte, action PolicyAction) ([]byte, bool) {
	// Apply transformation based on action options
	// This is a placeholder for custom transformation logic
	return payload, false
}

// Helper methods

func (pe *PolicyEngine) getApplicablePolicies(ctx context.Context, tenantID, endpointID, eventType, region string) ([]*DLPPolicy, error) {
	query := `
		SELECT policy_id, tenant_id, name, description, enabled, priority,
		       conditions_json, actions_json, endpoint_ids, event_types, regions,
		       created_at, updated_at
		FROM dlp_policies
		WHERE tenant_id = $1
		  AND enabled = true
		  AND (endpoint_ids IS NULL OR $2 = ANY(endpoint_ids))
		  AND (event_types IS NULL OR $3 = ANY(event_types))
		  AND (regions IS NULL OR $4 = ANY(regions))
		ORDER BY priority DESC`

	rows, err := pe.db.Query(ctx, query, tenantID, endpointID, eventType, region)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get applicable policies")
	}
	defer rows.Close()

	var policies []*DLPPolicy
	for rows.Next() {
		var policy DLPPolicy
		var conditionsJSON, actionsJSON []byte

		err := rows.Scan(
			&policy.PolicyID, &policy.TenantID, &policy.Name,
			&policy.Description, &policy.Enabled, &policy.Priority,
			&conditionsJSON, &actionsJSON, &policy.EndpointIDs,
			&policy.EventTypes, &policy.Regions,
			&policy.CreatedAt, &policy.UpdatedAt,
		)

		if err != nil {
			return nil, errors.Wrap(err, "failed to scan policy")
		}

		// Unmarshal conditions and actions
		if err := json.Unmarshal(conditionsJSON, &policy.Conditions); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal conditions")
		}

		if err := json.Unmarshal(actionsJSON, &policy.Actions); err != nil {
			return nil, errors.Wrap(err, "failed to unmarshal actions")
		}

		policies = append(policies, &policy)
	}

	return policies, nil
}

// validateLuhn validates a credit card number using Luhn algorithm
func (pe *PolicyEngine) validateLuhn(number string) bool {
	sum := 0
	alternate := false

	// Process digits from right to left
	for i := len(number) - 1; i >= 0; i-- {
		digit := int(number[i] - '0')
		if digit < 0 || digit > 9 {
			return false // Invalid digit
		}

		if alternate {
			digit *= 2
			if digit > 9 {
				digit = digit/10 + digit%10
			}
		}

		sum += digit
		alternate = !alternate
	}

	return sum%10 == 0
}