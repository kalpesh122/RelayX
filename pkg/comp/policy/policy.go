package policy

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/RelayX/Backend/pkg/comp/types"
)

type Engine struct {
	store PolicyStore
}

type PolicyStore interface {
	GetPolicies(ctx context.Context, tenantID string, active *bool) ([]types.Policy, error)
}

func New(store PolicyStore) *Engine {
	return &Engine{store: store}
}

func (e *Engine) EvaluatePreflight(ctx context.Context, tenantID string, req types.PreflightRequest) (*types.PreflightResponse, error) {
	active := true
	policies, err := e.store.GetPolicies(ctx, tenantID, &active)
	if err != nil {
		return nil, fmt.Errorf("failed to get policies: %w", err)
	}

	response := &types.PreflightResponse{
		Decision: "allow",
		Reasons:  []string{},
	}

	for _, policy := range policies {
		pack, err := e.parsePolicyPack(policy.JSON)
		if err != nil {
			return nil, fmt.Errorf("failed to parse policy pack %s: %w", policy.PackKey, err)
		}

		evaluation := e.evaluatePolicyPack(pack, req)
		if !evaluation.Pass {
			response.Decision = "deny"
			response.Reasons = append(response.Reasons, evaluation.Reasons...)
		}
	}

	return response, nil
}

func (e *Engine) parsePolicyPack(jsonData types.JSONB) (*types.PolicyPack, error) {
	var pack types.PolicyPack

	if policyKey, ok := jsonData["policy_key"].(string); ok {
		pack.PolicyKey = policyKey
	}

	if description, ok := jsonData["description"].(string); ok {
		pack.Description = description
	}

	if rulesData, ok := jsonData["rules"].([]interface{}); ok {
		for _, ruleData := range rulesData {
			if ruleMap, ok := ruleData.(map[string]interface{}); ok {
				rule := types.PolicyRule{}

				if whenData, ok := ruleMap["when"].(map[string]interface{}); ok {
					rule.When = whenData
				}

				if requireData, ok := ruleMap["require"].([]interface{}); ok {
					for _, req := range requireData {
						if reqStr, ok := req.(string); ok {
							rule.Require = append(rule.Require, reqStr)
						}
					}
				}

				pack.Rules = append(pack.Rules, rule)
			}
		}
	}

	return &pack, nil
}

func (e *Engine) evaluatePolicyPack(pack *types.PolicyPack, req types.PreflightRequest) types.PolicyEvaluation {
	evaluation := types.PolicyEvaluation{Pass: true, Reasons: []string{}}

	for _, rule := range pack.Rules {
		if e.matchesConditions(rule.When, req) {
			for _, requirement := range rule.Require {
				if !e.evaluateRequirement(requirement, req) {
					evaluation.Pass = false
					evaluation.Reasons = append(evaluation.Reasons, 
						fmt.Sprintf("Policy %s violated: %s", pack.PolicyKey, requirement))
				}
			}
		}
	}

	return evaluation
}

func (e *Engine) matchesConditions(when map[string]interface{}, req types.PreflightRequest) bool {
	for key, expectedValue := range when {
		actualValue := e.getValueFromRequest(key, req)
		if actualValue != expectedValue {
			return false
		}
	}
	return true
}

func (e *Engine) evaluateRequirement(requirement string, req types.PreflightRequest) bool {
	requirement = strings.TrimSpace(requirement)

	if strings.Contains(requirement, "==") {
		parts := strings.SplitN(requirement, "==", 2)
		if len(parts) != 2 {
			return false
		}
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		
		leftVal := e.getValueFromRequest(left, req)
		rightVal := e.parseValue(right)
		
		return e.compareValues(leftVal, rightVal, "==")
	}

	if strings.Contains(requirement, "!=") {
		parts := strings.SplitN(requirement, "!=", 2)
		if len(parts) != 2 {
			return false
		}
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		
		leftVal := e.getValueFromRequest(left, req)
		rightVal := e.parseValue(right)
		
		return e.compareValues(leftVal, rightVal, "!=")
	}

	if strings.Contains(requirement, " in ") {
		parts := strings.SplitN(requirement, " in ", 2)
		if len(parts) != 2 {
			return false
		}
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		
		leftVal := e.getValueFromRequest(left, req)
		rightList := e.parseList(right)
		
		return e.valueInList(leftVal, rightList)
	}

	if strings.Contains(requirement, " not in ") {
		parts := strings.SplitN(requirement, " not in ", 2)
		if len(parts) != 2 {
			return false
		}
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		
		leftVal := e.getValueFromRequest(left, req)
		rightList := e.parseList(right)
		
		return !e.valueInList(leftVal, rightList)
	}

	if strings.HasPrefix(requirement, "exists ") {
		field := strings.TrimSpace(strings.TrimPrefix(requirement, "exists "))
		val := e.getValueFromRequest(field, req)
		return val != nil
	}

	if strings.Contains(requirement, " regex ") {
		parts := strings.SplitN(requirement, " regex ", 2)
		if len(parts) != 2 {
			return false
		}
		left := strings.TrimSpace(parts[0])
		right := strings.TrimSpace(parts[1])
		
		leftVal := e.getValueFromRequest(left, req)
		pattern := e.parseValue(right)
		
		if leftStr, ok := leftVal.(string); ok {
			if patternStr, ok := pattern.(string); ok {
				patternStr = strings.Trim(patternStr, `"'`)
				matched, err := regexp.MatchString(patternStr, leftStr)
				return err == nil && matched
			}
		}
		return false
	}

	return true
}

func (e *Engine) getValueFromRequest(field string, req types.PreflightRequest) interface{} {
	parts := strings.Split(field, ".")
	
	switch parts[0] {
	case "change":
		return req.Change
	case "env":
		return req.Env
	case "subscription":
		if len(parts) > 1 && parts[1] == "region" {
			if region, ok := req.Params["subscription_region"]; ok {
				return region
			}
		}
	case "edgebridge":
		if len(parts) > 1 {
			switch parts[1] {
			case "mtls":
				if mtls, ok := req.Params["mtls"]; ok {
					return mtls
				}
			case "egress_ip":
				if ip, ok := req.Params["egress_ip"]; ok {
					return ip
				}
			}
		}
	case "trustmesh":
		if len(parts) > 1 && parts[1] == "residency" {
			if residency, ok := req.Params["residency"]; ok {
				return residency
			}
		}
	}

	if val, ok := req.Params[field]; ok {
		return val
	}

	return nil
}

func (e *Engine) parseValue(value string) interface{} {
	value = strings.TrimSpace(value)
	
	if value == "true" {
		return true
	}
	if value == "false" {
		return false
	}
	
	if strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		return strings.Trim(value, `"`)
	}
	if strings.HasPrefix(value, `'`) && strings.HasSuffix(value, `'`) {
		return strings.Trim(value, `'`)
	}
	
	return value
}

func (e *Engine) parseList(listStr string) []interface{} {
	listStr = strings.TrimSpace(listStr)
	if !strings.HasPrefix(listStr, "[") || !strings.HasSuffix(listStr, "]") {
		return []interface{}{}
	}
	
	content := strings.Trim(listStr, "[]")
	if content == "" {
		return []interface{}{}
	}
	
	var items []interface{}
	parts := strings.Split(content, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			items = append(items, e.parseValue(part))
		}
	}
	
	return items
}

func (e *Engine) compareValues(left, right interface{}, op string) bool {
	switch op {
	case "==":
		return fmt.Sprintf("%v", left) == fmt.Sprintf("%v", right)
	case "!=":
		return fmt.Sprintf("%v", left) != fmt.Sprintf("%v", right)
	}
	return false
}

func (e *Engine) valueInList(value interface{}, list []interface{}) bool {
	valueStr := fmt.Sprintf("%v", value)
	for _, item := range list {
		if fmt.Sprintf("%v", item) == valueStr {
			return true
		}
	}
	return false
}

func (e *Engine) ValidatePolicyPack(pack *types.PolicyPack) error {
	if pack.PolicyKey == "" {
		return fmt.Errorf("policy_key is required")
	}

	for i, rule := range pack.Rules {
		if len(rule.When) == 0 {
			return fmt.Errorf("rule %d: when conditions cannot be empty", i)
		}
		if len(rule.Require) == 0 {
			return fmt.Errorf("rule %d: require statements cannot be empty", i)
		}
		
		for j, req := range rule.Require {
			if err := e.validateRequirementSyntax(req); err != nil {
				return fmt.Errorf("rule %d, requirement %d: %w", i, j, err)
			}
		}
	}

	return nil
}

func (e *Engine) validateRequirementSyntax(requirement string) error {
	requirement = strings.TrimSpace(requirement)
	if requirement == "" {
		return fmt.Errorf("requirement cannot be empty")
	}

	operators := []string{"==", "!=", " in ", " not in ", " regex "}
	hasOperator := false
	
	for _, op := range operators {
		if strings.Contains(requirement, op) {
			hasOperator = true
			break
		}
	}
	
	if !hasOperator && !strings.HasPrefix(requirement, "exists ") {
		return fmt.Errorf("requirement must contain a valid operator (==, !=, in, not in, regex, exists)")
	}

	return nil
}