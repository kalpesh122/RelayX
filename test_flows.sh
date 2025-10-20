#!/bin/bash

# Comprehensive API Flow Testing Script for RelayX Backend
# This script tests all user flows, API endpoints, and integrations

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

# Configuration
BASE_URL="${BASE_URL:-http://localhost:8080}"
TENANT_ID="${TENANT_ID:-test-tenant-123}"
API_TOKEN="${API_TOKEN:-test-token-456}"
ADMIN_TOKEN="${ADMIN_TOKEN:-admin-token-789}"

# Test results
TOTAL_TESTS=0
PASSED_TESTS=0
FAILED_TESTS=0

log() {
    echo -e "${BLUE}[$(date +'%Y-%m-%d %H:%M:%S')] $1${NC}"
}

success() {
    echo -e "${GREEN}✅ $1${NC}"
    ((PASSED_TESTS++))
}

error() {
    echo -e "${RED}❌ $1${NC}"
    ((FAILED_TESTS++))
}

warning() {
    echo -e "${YELLOW}⚠️  $1${NC}"
}

# Test helper function
test_api() {
    local method="$1"
    local endpoint="$2"
    local expected_status="$3"
    local data="$4"
    local headers="$5"
    local test_name="$6"
    
    ((TOTAL_TESTS++))
    
    log "Testing: $test_name"
    log "  Method: $method"
    log "  Endpoint: $endpoint"
    
    # Build curl command
    local curl_cmd="curl -s -w '%{http_code}' -X $method"
    
    # Add headers
    if [[ -n "$headers" ]]; then
        while IFS= read -r header; do
            curl_cmd="$curl_cmd -H '$header'"
        done <<< "$headers"
    fi
    
    # Add data for POST/PUT requests
    if [[ -n "$data" && ($method == "POST" || $method == "PUT") ]]; then
        curl_cmd="$curl_cmd -H 'Content-Type: application/json' -d '$data'"
    fi
    
    curl_cmd="$curl_cmd '$BASE_URL$endpoint'"
    
    # Execute request
    local response
    response=$(eval "$curl_cmd" 2>/dev/null || echo "000")
    
    # Extract status code (last 3 characters)
    local status_code="${response: -3}"
    local response_body="${response%???}"
    
    log "  Expected: $expected_status, Got: $status_code"
    
    if [[ "$status_code" == "$expected_status" ]]; then
        success "$test_name"
        if [[ -n "$response_body" && "$response_body" != "null" ]]; then
            echo "  Response: ${response_body:0:100}$([ ${#response_body} -gt 100 ] && echo '...')"
        fi
    else
        error "$test_name - Expected $expected_status, got $status_code"
        if [[ -n "$response_body" ]]; then
            echo "  Response: $response_body"
        fi
    fi
    echo
}

# Wait for service to be ready
wait_for_service() {
    local service_port="$1"
    local service_name="$2"
    local max_attempts=30
    local attempt=1
    
    log "Waiting for $service_name to be ready on port $service_port..."
    
    while [[ $attempt -le $max_attempts ]]; do
        if curl -s "http://localhost:$service_port/health" >/dev/null 2>&1; then
            success "$service_name is ready"
            return 0
        fi
        
        log "Attempt $attempt/$max_attempts - $service_name not ready yet..."
        sleep 2
        ((attempt++))
    done
    
    error "$service_name failed to start within timeout"
    return 1
}

# Test ComplianceHub flows
test_compliancehub() {
    echo
    log "🔍 Testing ComplianceHub API Flows"
    echo "=================================="
    
    local headers="Authorization: Bearer $API_TOKEN"
    
    # Health checks
    test_api "GET" "/health" "200" "" "" "ComplianceHub Health Check"
    test_api "GET" "/ready" "200" "" "" "ComplianceHub Ready Check"
    
    # Framework management flow
    test_api "GET" "/v1/compliance/frameworks?tenant_id=$TENANT_ID" "200" "" "$headers" "Get Compliance Frameworks"
    
    # Controls flow
    test_api "GET" "/v1/compliance/controls?tenant_id=$TENANT_ID" "200" "" "$headers" "Get All Controls"
    test_api "GET" "/v1/compliance/controls?framework=soc2&tenant_id=$TENANT_ID" "200" "" "$headers" "Get SOC2 Controls"
    
    # Run control flow
    test_api "POST" "/v1/compliance/controls/access_control/run?tenant_id=$TENANT_ID" "200" "" "$headers" "Run Access Control"
    
    # Status and violations
    test_api "GET" "/v1/compliance/status/summary?tenant_id=$TENANT_ID" "200" "" "$headers" "Get Compliance Status Summary"
    test_api "GET" "/v1/compliance/violations?tenant_id=$TENANT_ID" "200" "" "$headers" "Get Compliance Violations"
    
    # Policy management flow
    test_api "GET" "/v1/compliance/policies?tenant_id=$TENANT_ID" "200" "" "$headers" "Get Policies"
    test_api "GET" "/v1/compliance/policies?tenant_id=$TENANT_ID&active=true" "200" "" "$headers" "Get Active Policies"
    
    # Policy update flow
    local policy_data='{"json": {"rules": [{"action": "allow", "resource": "*"}]}, "active": true}'
    test_api "PUT" "/v1/compliance/policies/pol_123?tenant_id=$TENANT_ID" "200" "$policy_data" "$headers" "Update Policy"
    
    # Preflight evaluation
    local preflight_data='{"policy_id": "pol_123", "context": {"environment": "production"}}'
    test_api "POST" "/v1/compliance/preflight?tenant_id=$TENANT_ID" "200" "$preflight_data" "$headers" "Preflight Policy Evaluation"
    
    # Evidence collection flow
    local evidence_data='{"control_key": "access_control", "evidence_type": "logs"}'
    test_api "POST" "/v1/compliance/evidence/collect?tenant_id=$TENANT_ID" "501" "$evidence_data" "$headers" "Collect Evidence (Not Implemented)"
    test_api "GET" "/v1/compliance/evidence/evi_123" "200" "" "$headers" "Get Evidence"
    
    # Audit pack generation flow
    local audit_data='{"framework": "soc2", "since": "2024-01-01T00:00:00Z", "until": "2024-03-31T23:59:59Z"}'
    test_api "POST" "/v1/compliance/audit-packs?tenant_id=$TENANT_ID" "201" "$audit_data" "$headers" "Create Audit Pack"
    test_api "GET" "/v1/compliance/audit-packs/pack_123" "200" "" "$headers" "Get Audit Pack"
    
    # Auditor session management flow
    local session_data='{"scope": ["frameworks", "controls"], "expires_at": "2024-12-31T23:59:59Z"}'
    test_api "POST" "/v1/compliance/auditors/sessions?tenant_id=$TENANT_ID" "201" "$session_data" "$headers" "Create Auditor Session"
    test_api "DELETE" "/v1/compliance/auditors/sessions/session_123?tenant_id=$TENANT_ID" "200" "" "$headers" "Delete Auditor Session"
    
    # Vendor management (not implemented)
    test_api "GET" "/v1/compliance/vendors" "501" "" "$headers" "Get Vendors (Not Implemented)"
    test_api "POST" "/v1/compliance/vendors" "501" "" "$headers" "Create Vendor (Not Implemented)"
    test_api "POST" "/v1/compliance/dpia" "501" "" "$headers" "Create DPIA (Not Implemented)"
}

# Test RevenueGrid flows
test_revenuegrid() {
    echo
    log "💰 Testing RevenueGrid API Flows"
    echo "================================"
    
    local headers="Authorization: Bearer $API_TOKEN
X-Tenant-ID: $TENANT_ID"
    local admin_headers="Authorization: Bearer $ADMIN_TOKEN"
    
    # Health check
    test_api "GET" "/health" "200" "" "" "RevenueGrid Health Check"
    
    # Usage metering flow
    local meter_data='{"tenant_id": "'$TENANT_ID'", "feature_id": "api_calls", "metric_id": "requests", "value": 100, "timestamp": "2024-01-01T00:00:00Z"}'
    test_api "POST" "/v1/runtime/meter" "202" "$meter_data" "$headers" "Submit Usage Event"
    
    # Usage retrieval flow
    test_api "GET" "/v1/runtime/usage" "200" "" "$headers" "Get Usage Data"
    test_api "GET" "/v1/runtime/usage?feature_id=550e8400-e29b-41d4-a716-446655440000" "200" "" "$headers" "Get Usage by Feature"
    
    # Entitlement check flow
    local entitlement_data='{"tenant_id": "'$TENANT_ID'", "feature_id": "api_calls", "requested_usage": 50}'
    test_api "POST" "/v1/runtime/entitlements/check" "200" "$entitlement_data" "$headers" "Check Entitlement"
    
    # Quote generation flow
    local quote_data='{"tenant_id": "'$TENANT_ID'", "features": [{"feature_id": "api_calls", "quantity": 10000}]}'
    test_api "POST" "/v1/runtime/quotes" "200" "$quote_data" "$headers" "Generate Quote"
    
    # Invoice management flow (admin)
    local invoice_data='{"customer_id": "550e8400-e29b-41d4-a716-446655440000"}'
    test_api "POST" "/v1/admin/invoices" "201" "$invoice_data" "$admin_headers" "Create Invoice"
    test_api "GET" "/v1/admin/invoices/550e8400-e29b-41d4-a716-446655440000" "404" "" "$admin_headers" "Get Invoice (Not Found)"
    test_api "POST" "/v1/admin/invoices/550e8400-e29b-41d4-a716-446655440000/finalize" "404" "" "$admin_headers" "Finalize Invoice"
    
    # Payment processing flow
    local payment_data='{"invoice_id": "550e8400-e29b-41d4-a716-446655440000", "gateway": "stripe"}'
    test_api "POST" "/v1/admin/payments" "201" "$payment_data" "$admin_headers" "Create Payment"
    
    # Webhook handling
    local webhook_data='{"type": "payment_intent.succeeded", "data": {"object": {"id": "pi_123"}}}'
    test_api "POST" "/v1/admin/webhooks/stripe" "200" "$webhook_data" "Stripe-Signature: test_signature" "Handle Stripe Webhook"
    test_api "POST" "/v1/admin/webhooks/razorpay" "200" "$webhook_data" "X-Razorpay-Signature: test_signature" "Handle Razorpay Webhook"
    test_api "POST" "/v1/admin/webhooks/invalid" "400" "$webhook_data" "" "Handle Invalid Gateway Webhook"
}

# Test TraceGraph flows
test_tracegraph() {
    echo
    log "🔍 Testing TraceGraph API Flows"
    echo "==============================="
    
    local headers="Authorization: Bearer $API_TOKEN
X-Tenant-ID: $TENANT_ID"
    
    # Identity lineage lookup flow
    local lookup_data='{"identity": {"kind": "email", "value": "user@example.com"}, "since": "2024-01-01T00:00:00Z", "until": "2024-01-31T23:59:59Z"}'
    test_api "POST" "/v1/trace/lookup" "200" "$lookup_data" "$headers" "Identity Lineage Lookup"
    
    # Field mapping flow
    local fieldmap_data='{"path": "user.email", "since": "2024-01-01T00:00:00Z", "until": "2024-01-31T23:59:59Z"}'
    test_api "POST" "/v1/trace/field-map" "200" "$fieldmap_data" "$headers" "Field Mapping Query"
    
    # Erasure campaign flows
    local campaign_data='{"identity": {"kind": "email", "value": "user@example.com"}, "dry_run": true, "since": "2024-01-01T00:00:00Z"}'
    test_api "POST" "/v1/trace/erasure-campaigns" "200" "$campaign_data" "$headers" "Create Dry Run Campaign"
    
    local real_campaign_data='{"identity": {"kind": "email", "value": "user@example.com"}, "dry_run": false}'
    test_api "POST" "/v1/trace/erasure-campaigns" "201" "$real_campaign_data" "$headers" "Create Real Campaign"
    
    test_api "GET" "/v1/trace/erasure-campaigns/camp_123" "404" "" "$headers" "Get Campaign Status"
    test_api "DELETE" "/v1/trace/erasure-campaigns/camp_123" "200" "" "$headers" "Cancel Campaign"
    
    # Task retry flow
    test_api "POST" "/v1/trace/erasure-campaigns/tasks/123/retry" "200" "" "$headers" "Retry Erasure Task"
    
    # Vendor management flows
    local vendor_data='{"vendor_id": "salesforce", "name": "Salesforce CRM", "erasure_api_kind": "rest", "auth_config": {"type": "oauth2"}}'
    test_api "POST" "/v1/trace/vendors" "201" "$vendor_data" "$headers" "Create Vendor"
    test_api "GET" "/v1/trace/vendors" "200" "" "$headers" "List Vendors"
    test_api "GET" "/v1/trace/vendors/salesforce" "200" "" "$headers" "Get Vendor Details"
    test_api "PUT" "/v1/trace/vendors/salesforce" "200" "$vendor_data" "$headers" "Update Vendor"
    
    # Endpoint mapping
    local mapping_data='{"endpoint_id": "ep_123", "vendor_id": "salesforce"}'
    test_api "POST" "/v1/trace/endpoint-mappings" "201" "$mapping_data" "$headers" "Create Endpoint Mapping"
    
    # Retention policy management
    local retention_data='{"path": "user.email", "keep_days": 365, "action": "delete"}'
    test_api "PUT" "/v1/trace/retention" "200" "$retention_data" "$headers" "Update Retention Policy"
}

# Test error handling and edge cases
test_error_handling() {
    echo
    log "🚨 Testing Error Handling & Edge Cases"
    echo "======================================"
    
    # Authentication errors
    test_api "GET" "/v1/compliance/frameworks" "401" "" "" "Missing Authentication"
    test_api "GET" "/v1/compliance/frameworks" "401" "" "Authorization: Bearer invalid_token" "Invalid Token"
    
    # Missing required parameters
    test_api "GET" "/v1/compliance/controls" "400" "" "Authorization: Bearer $API_TOKEN" "Missing Tenant ID"
    test_api "POST" "/v1/compliance/controls/test/run" "400" "" "Authorization: Bearer $API_TOKEN" "Missing Tenant ID in Control Run"
    
    # Invalid JSON payloads
    test_api "POST" "/v1/runtime/meter" "400" "invalid json" "Authorization: Bearer $API_TOKEN" "Invalid JSON Payload"
    
    # Non-existent resources
    test_api "GET" "/v1/compliance/evidence/nonexistent" "404" "" "Authorization: Bearer $API_TOKEN" "Non-existent Evidence"
    test_api "GET" "/v1/trace/erasure-campaigns/nonexistent" "404" "" "Authorization: Bearer $API_TOKEN\nX-Tenant-ID: $TENANT_ID" "Non-existent Campaign"
    
    # Invalid UUIDs
    test_api "GET" "/v1/admin/invoices/invalid-uuid" "400" "" "Authorization: Bearer $ADMIN_TOKEN" "Invalid UUID Format"
    
    # Rate limiting (if implemented)
    # This would require multiple rapid requests to test
    
    # Invalid enum values
    local invalid_vendor_data='{"vendor_id": "test", "name": "Test", "erasure_api_kind": "invalid_kind", "auth_config": {}}'
    test_api "POST" "/v1/trace/vendors" "400" "$invalid_vendor_data" "Authorization: Bearer $API_TOKEN\nX-Tenant-ID: $TENANT_ID" "Invalid Erasure API Kind"
    
    # Invalid webhook gateways
    test_api "POST" "/v1/admin/webhooks/unknown" "400" "{}" "" "Unknown Webhook Gateway"
    
    # Malformed request bodies
    test_api "POST" "/v1/compliance/preflight?tenant_id=$TENANT_ID" "400" "{" "Authorization: Bearer $API_TOKEN" "Malformed JSON"
}

# Test authentication flows
test_authentication() {
    echo
    log "🔐 Testing Authentication & Authorization Flows"
    echo "=============================================="
    
    # Test different auth methods
    test_api "GET" "/v1/compliance/frameworks?tenant_id=$TENANT_ID" "200" "" "Authorization: Bearer $API_TOKEN" "Bearer Token Auth"
    
    # Test admin vs regular user permissions
    test_api "POST" "/v1/admin/invoices" "401" '{"customer_id": "550e8400-e29b-41d4-a716-446655440000"}' "Authorization: Bearer $API_TOKEN" "Regular User Admin Access (Should Fail)"
    test_api "POST" "/v1/admin/invoices" "201" '{"customer_id": "550e8400-e29b-41d4-a716-446655440000"}' "Authorization: Bearer $ADMIN_TOKEN" "Admin User Admin Access"
    
    # Test tenant isolation
    test_api "GET" "/v1/compliance/controls?tenant_id=other-tenant" "200" "" "Authorization: Bearer $API_TOKEN" "Different Tenant Access"
    
    # Test missing headers
    test_api "POST" "/v1/runtime/meter" "400" '{"tenant_id": "'$TENANT_ID'", "value": 1}' "Authorization: Bearer $API_TOKEN" "Missing X-Tenant-ID Header"
    
    # Test expired tokens (would need implementation)
    # test_api "GET" "/v1/compliance/frameworks" "401" "" "Authorization: Bearer expired_token" "Expired Token"
}

# Run comprehensive flow tests
run_comprehensive_tests() {
    echo
    log "🧪 Starting Comprehensive RelayX API Flow Tests"
    echo "=============================================="
    echo
    
    # Test each service flows
    test_compliancehub
    test_revenuegrid  
    test_tracegraph
    test_error_handling
    test_authentication
    
    echo
    log "📊 Test Summary"
    echo "==============="
    echo "Total Tests: $TOTAL_TESTS"
    echo "Passed: $PASSED_TESTS"
    echo "Failed: $FAILED_TESTS"
    echo "Success Rate: $(( PASSED_TESTS * 100 / TOTAL_TESTS ))%"
    echo
    
    if [[ $FAILED_TESTS -eq 0 ]]; then
        success "All tests passed! 🎉"
        return 0
    else
        error "$FAILED_TESTS tests failed"
        return 1
    fi
}

# Main execution
main() {
    case "${1:-all}" in
        "compliance"|"comp")
            test_compliancehub
            ;;
        "revenue"|"rev")
            test_revenuegrid
            ;;
        "trace")
            test_tracegraph
            ;;
        "errors")
            test_error_handling
            ;;
        "auth")
            test_authentication
            ;;
        "all")
            run_comprehensive_tests
            ;;
        "help"|"-h"|"--help")
            echo "Usage: $0 [test_type]"
            echo "Test types:"
            echo "  compliance, comp  - Test ComplianceHub flows"
            echo "  revenue, rev      - Test RevenueGrid flows"
            echo "  trace            - Test TraceGraph flows"
            echo "  errors           - Test error handling"
            echo "  auth             - Test authentication"
            echo "  all              - Run all tests (default)"
            echo "  help             - Show this help"
            echo
            echo "Environment variables:"
            echo "  BASE_URL         - API base URL (default: http://localhost:8080)"
            echo "  TENANT_ID        - Test tenant ID (default: test-tenant-123)"
            echo "  API_TOKEN        - API authentication token (default: test-token-456)"
            echo "  ADMIN_TOKEN      - Admin authentication token (default: admin-token-789)"
            exit 0
            ;;
        *)
            error "Unknown test type: $1"
            echo "Run '$0 help' for usage information"
            exit 1
            ;;
    esac
}

# Run the script
main "$@"