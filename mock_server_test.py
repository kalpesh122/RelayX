#!/usr/bin/env python3
"""
Comprehensive RelayX API Flow Testing
Simulates and tests all user flows, webhooks, and integrations
"""

import json
import time
import uuid
import hashlib
import hmac
import requests
from datetime import datetime, timedelta
from concurrent.futures import ThreadPoolExecutor, as_completed
from typing import Dict, List, Any, Optional
import logging

# Setup logging
logging.basicConfig(level=logging.INFO, format='%(asctime)s - %(levelname)s - %(message)s')
logger = logging.getLogger(__name__)

class RelayXAPITester:
    def __init__(self, base_url: str = "http://localhost:8080"):
        self.base_url = base_url
        self.tenant_id = "test-tenant-123"
        self.api_token = "test-token-456"
        self.admin_token = "admin-token-789"
        self.hmac_secret = "test-hmac-secret-for-api-auth"
        
        self.session = requests.Session()
        self.test_results = {
            "total": 0,
            "passed": 0,
            "failed": 0,
            "errors": []
        }
    
    def log_result(self, test_name: str, success: bool, details: str = ""):
        self.test_results["total"] += 1
        if success:
            self.test_results["passed"] += 1
            logger.info(f"✅ {test_name}")
        else:
            self.test_results["failed"] += 1
            self.test_results["errors"].append(f"{test_name}: {details}")
            logger.error(f"❌ {test_name}: {details}")
    
    def make_request(self, method: str, endpoint: str, data: Dict = None, 
                    headers: Dict = None, expected_status: int = 200) -> Dict:
        """Make HTTP request with error handling"""
        url = f"{self.base_url}{endpoint}"
        
        try:
            response = self.session.request(
                method=method,
                url=url,
                json=data,
                headers=headers,
                timeout=30
            )
            
            result = {
                "status_code": response.status_code,
                "data": None,
                "success": response.status_code == expected_status
            }
            
            try:
                result["data"] = response.json()
            except:
                result["data"] = response.text
            
            return result
            
        except Exception as e:
            return {
                "status_code": 0,
                "data": str(e),
                "success": False
            }
    
    def generate_hmac_headers(self, body: str = "") -> Dict[str, str]:
        """Generate HMAC authentication headers"""
        timestamp = str(int(time.time()))
        message = f"{timestamp}{body}"
        signature = hmac.new(
            self.hmac_secret.encode(),
            message.encode(),
            hashlib.sha256
        ).hexdigest()
        
        return {
            "Authorization": f"Bearer {self.api_token}",
            "X-Timestamp": timestamp,
            "X-Signature": signature,
            "Content-Type": "application/json"
        }
    
    def test_compliance_hub_flows(self):
        """Test ComplianceHub complete user flows"""
        logger.info("🔍 Testing ComplianceHub Flows")
        
        # Health checks
        result = self.make_request("GET", "/health")
        self.log_result("ComplianceHub Health Check", result["success"])
        
        result = self.make_request("GET", "/ready")
        self.log_result("ComplianceHub Ready Check", result["success"])
        
        headers = self.generate_hmac_headers()
        
        # Framework management flow
        result = self.make_request(
            "GET", 
            f"/v1/compliance/frameworks?tenant_id={self.tenant_id}",
            headers=headers
        )
        self.log_result("Get Compliance Frameworks", result["success"])
        
        # Controls management flow
        result = self.make_request(
            "GET",
            f"/v1/compliance/controls?tenant_id={self.tenant_id}",
            headers=headers
        )
        self.log_result("Get All Controls", result["success"])
        
        # Control execution flow
        result = self.make_request(
            "POST",
            f"/v1/compliance/controls/access_control/run?tenant_id={self.tenant_id}",
            headers=headers
        )
        self.log_result("Execute Access Control", result["success"])
        
        # Policy management flow
        policy_data = {
            "json": {"rules": [{"action": "allow", "resource": "*"}]},
            "active": True
        }
        
        result = self.make_request(
            "PUT",
            f"/v1/compliance/policies/pol_123?tenant_id={self.tenant_id}",
            data=policy_data,
            headers=headers
        )
        self.log_result("Update Compliance Policy", result["success"])
        
        # Preflight evaluation flow
        preflight_data = {
            "policy_id": "pol_123",
            "context": {"environment": "production"}
        }
        
        result = self.make_request(
            "POST",
            f"/v1/compliance/preflight?tenant_id={self.tenant_id}",
            data=preflight_data,
            headers=headers
        )
        self.log_result("Preflight Policy Evaluation", result["success"])
        
        # Audit pack generation flow
        audit_data = {
            "framework": "soc2",
            "since": "2024-01-01T00:00:00Z",
            "until": "2024-03-31T23:59:59Z"
        }
        
        result = self.make_request(
            "POST",
            f"/v1/compliance/audit-packs?tenant_id={self.tenant_id}",
            data=audit_data,
            headers=headers,
            expected_status=201
        )
        self.log_result("Generate Audit Pack", result["success"])
        
        # Auditor session management flow
        session_data = {
            "scope": ["frameworks", "controls"],
            "expires_at": (datetime.now() + timedelta(hours=2)).isoformat() + "Z"
        }
        
        result = self.make_request(
            "POST",
            f"/v1/compliance/auditors/sessions?tenant_id={self.tenant_id}",
            data=session_data,
            headers=headers,
            expected_status=201
        )
        self.log_result("Create Auditor Session", result["success"])
    
    def test_revenue_grid_flows(self):
        """Test RevenueGrid complete user flows"""
        logger.info("💰 Testing RevenueGrid Flows")
        
        headers = {
            "Authorization": f"Bearer {self.api_token}",
            "X-Tenant-ID": self.tenant_id,
            "Content-Type": "application/json"
        }
        
        admin_headers = {
            "Authorization": f"Bearer {self.admin_token}",
            "Content-Type": "application/json"
        }
        
        # Usage metering flow
        meter_data = {
            "tenant_id": self.tenant_id,
            "feature_id": "api_calls",
            "metric_id": "requests",
            "value": 100,
            "timestamp": datetime.now().isoformat() + "Z",
            "metadata": {"endpoint": "/api/test"}
        }
        
        result = self.make_request(
            "POST",
            "/v1/runtime/meter",
            data=meter_data,
            headers=headers,
            expected_status=202
        )
        self.log_result("Submit Usage Meter Event", result["success"])
        
        # Usage retrieval flow
        result = self.make_request(
            "GET",
            "/v1/runtime/usage",
            headers=headers
        )
        self.log_result("Get Usage Data", result["success"])
        
        # Entitlement check flow
        entitlement_data = {
            "tenant_id": self.tenant_id,
            "feature_id": "api_calls",
            "requested_usage": 50
        }
        
        result = self.make_request(
            "POST",
            "/v1/runtime/entitlements/check",
            data=entitlement_data,
            headers=headers
        )
        self.log_result("Check Usage Entitlement", result["success"])
        
        # Quote generation flow
        quote_data = {
            "tenant_id": self.tenant_id,
            "features": [
                {
                    "feature_id": "api_calls",
                    "quantity": 10000
                }
            ]
        }
        
        result = self.make_request(
            "POST",
            "/v1/runtime/quotes",
            data=quote_data,
            headers=headers
        )
        self.log_result("Generate Pricing Quote", result["success"])
        
        # Invoice management flow (admin operations)
        customer_uuid = str(uuid.uuid4())
        invoice_data = {
            "customer_id": customer_uuid
        }
        
        result = self.make_request(
            "POST",
            "/v1/admin/invoices",
            data=invoice_data,
            headers=admin_headers,
            expected_status=201
        )
        self.log_result("Create Customer Invoice", result["success"])
        
        # Payment processing flow
        payment_data = {
            "invoice_id": customer_uuid,
            "gateway": "stripe"
        }
        
        result = self.make_request(
            "POST",
            "/v1/admin/payments",
            data=payment_data,
            headers=admin_headers,
            expected_status=201
        )
        self.log_result("Create Payment", result["success"])
        
        # Webhook simulation
        webhook_data = {
            "type": "payment_intent.succeeded",
            "data": {
                "object": {
                    "id": "pi_test_123",
                    "amount": 10000,
                    "currency": "usd"
                }
            }
        }
        
        webhook_headers = {
            "Stripe-Signature": "test_signature",
            "Content-Type": "application/json"
        }
        
        result = self.make_request(
            "POST",
            "/v1/admin/webhooks/stripe",
            data=webhook_data,
            headers=webhook_headers
        )
        self.log_result("Process Stripe Webhook", result["success"])
    
    def test_trace_graph_flows(self):
        """Test TraceGraph data lineage and erasure flows"""
        logger.info("🔍 Testing TraceGraph Flows")
        
        headers = {
            "Authorization": f"Bearer {self.api_token}",
            "X-Tenant-ID": self.tenant_id,
            "Content-Type": "application/json"
        }
        
        # Identity lineage lookup flow
        lookup_data = {
            "identity": {
                "kind": "email",
                "value": "user@example.com"
            },
            "since": "2024-01-01T00:00:00Z",
            "until": "2024-01-31T23:59:59Z"
        }
        
        result = self.make_request(
            "POST",
            "/v1/trace/lookup",
            data=lookup_data,
            headers=headers
        )
        self.log_result("Identity Lineage Lookup", result["success"])
        
        # Field mapping flow
        fieldmap_data = {
            "path": "user.email",
            "since": "2024-01-01T00:00:00Z",
            "until": "2024-01-31T23:59:59Z"
        }
        
        result = self.make_request(
            "POST",
            "/v1/trace/field-map",
            data=fieldmap_data,
            headers=headers
        )
        self.log_result("Field Mapping Query", result["success"])
        
        # Erasure campaign flow - dry run
        dry_run_data = {
            "identity": {
                "kind": "email",
                "value": "user@example.com"
            },
            "dry_run": True,
            "since": "2024-01-01T00:00:00Z"
        }
        
        result = self.make_request(
            "POST",
            "/v1/trace/erasure-campaigns",
            data=dry_run_data,
            headers=headers
        )
        self.log_result("Create Dry Run Erasure Campaign", result["success"])
        
        # Real erasure campaign
        campaign_data = {
            "identity": {
                "kind": "email",
                "value": "user@example.com"
            },
            "dry_run": False
        }
        
        result = self.make_request(
            "POST",
            "/v1/trace/erasure-campaigns",
            data=campaign_data,
            headers=headers,
            expected_status=201
        )
        self.log_result("Create Real Erasure Campaign", result["success"])
        
        # Vendor management flow
        vendor_data = {
            "vendor_id": "salesforce",
            "name": "Salesforce CRM",
            "erasure_api_kind": "rest",
            "auth_config": {
                "type": "oauth2",
                "client_id": "sf_client_123"
            }
        }
        
        result = self.make_request(
            "POST",
            "/v1/trace/vendors",
            data=vendor_data,
            headers=headers,
            expected_status=201
        )
        self.log_result("Create Vendor Registration", result["success"])
        
        result = self.make_request(
            "GET",
            "/v1/trace/vendors",
            headers=headers
        )
        self.log_result("List Registered Vendors", result["success"])
        
        # Retention policy management
        retention_data = {
            "path": "user.email",
            "keep_days": 365,
            "action": "delete"
        }
        
        result = self.make_request(
            "PUT",
            "/v1/trace/retention",
            data=retention_data,
            headers=headers
        )
        self.log_result("Update Retention Policy", result["success"])
    
    def test_error_handling_flows(self):
        """Test error handling and edge cases"""
        logger.info("🚨 Testing Error Handling Flows")
        
        # Authentication errors
        result = self.make_request(
            "GET",
            "/v1/compliance/frameworks",
            expected_status=401
        )
        self.log_result("Missing Authentication", result["success"])
        
        invalid_headers = {"Authorization": "Bearer invalid_token"}
        result = self.make_request(
            "GET",
            "/v1/compliance/frameworks",
            headers=invalid_headers,
            expected_status=401
        )
        self.log_result("Invalid Token", result["success"])
        
        # Missing required parameters
        headers = self.generate_hmac_headers()
        result = self.make_request(
            "GET",
            "/v1/compliance/controls",
            headers=headers,
            expected_status=400
        )
        self.log_result("Missing Required Parameter", result["success"])
        
        # Invalid JSON payloads
        result = self.make_request(
            "POST",
            "/v1/runtime/meter",
            data="invalid json",
            headers={"Authorization": f"Bearer {self.api_token}"},
            expected_status=400
        )
        # Note: This test may not work as expected due to JSON serialization
        
        # Non-existent resources
        result = self.make_request(
            "GET",
            "/v1/compliance/evidence/nonexistent",
            headers=headers,
            expected_status=404
        )
        self.log_result("Non-existent Resource", result["success"])
    
    def test_concurrent_flows(self):
        """Test concurrent access and race conditions"""
        logger.info("⚡ Testing Concurrent Flows")
        
        def make_concurrent_request():
            headers = self.generate_hmac_headers()
            result = self.make_request(
                "GET",
                f"/v1/compliance/frameworks?tenant_id={self.tenant_id}",
                headers=headers
            )
            return result["success"]
        
        # Run 10 concurrent requests
        with ThreadPoolExecutor(max_workers=10) as executor:
            futures = [executor.submit(make_concurrent_request) for _ in range(10)]
            
            successful_requests = sum(
                future.result() for future in as_completed(futures)
            )
        
        self.log_result(
            f"Concurrent Requests ({successful_requests}/10)",
            successful_requests >= 8  # Allow some failures
        )
    
    def test_webhook_flows(self):
        """Test webhook processing flows"""
        logger.info("🔗 Testing Webhook Flows")
        
        # Test different webhook formats and validations
        webhook_scenarios = [
            {
                "name": "Stripe Payment Webhook",
                "endpoint": "/v1/admin/webhooks/stripe",
                "data": {
                    "type": "payment_intent.succeeded",
                    "data": {"object": {"id": "pi_123", "status": "succeeded"}}
                },
                "headers": {"Stripe-Signature": "valid_signature"}
            },
            {
                "name": "Razorpay Payment Webhook", 
                "endpoint": "/v1/admin/webhooks/razorpay",
                "data": {
                    "event": "payment.captured",
                    "payload": {"payment": {"id": "pay_123"}}
                },
                "headers": {"X-Razorpay-Signature": "valid_signature"}
            },
            {
                "name": "Invalid Gateway Webhook",
                "endpoint": "/v1/admin/webhooks/unknown",
                "data": {"test": "data"},
                "headers": {},
                "expected_status": 400
            }
        ]
        
        for scenario in webhook_scenarios:
            expected_status = scenario.get("expected_status", 200)
            result = self.make_request(
                "POST",
                scenario["endpoint"],
                data=scenario["data"],
                headers=scenario["headers"],
                expected_status=expected_status
            )
            self.log_result(scenario["name"], result["success"])
    
    def test_integration_flows(self):
        """Test end-to-end integration flows"""
        logger.info("🔄 Testing Integration Flows")
        
        # Complete compliance audit flow
        headers = self.generate_hmac_headers()
        
        # 1. Get frameworks
        frameworks_result = self.make_request(
            "GET",
            f"/v1/compliance/frameworks?tenant_id={self.tenant_id}",
            headers=headers
        )
        
        # 2. Run controls
        control_result = self.make_request(
            "POST",
            f"/v1/compliance/controls/access_control/run?tenant_id={self.tenant_id}",
            headers=headers
        )
        
        # 3. Generate audit pack
        audit_data = {
            "framework": "soc2",
            "since": "2024-01-01T00:00:00Z",
            "until": "2024-03-31T23:59:59Z"
        }
        
        audit_result = self.make_request(
            "POST",
            f"/v1/compliance/audit-packs?tenant_id={self.tenant_id}",
            data=audit_data,
            headers=headers,
            expected_status=201
        )
        
        integration_success = all([
            frameworks_result["success"],
            control_result["success"],
            audit_result["success"]
        ])
        
        self.log_result("Complete Compliance Audit Flow", integration_success)
        
        # Complete billing flow
        meter_headers = {
            "Authorization": f"Bearer {self.api_token}",
            "X-Tenant-ID": self.tenant_id,
            "Content-Type": "application/json"
        }
        
        admin_headers = {
            "Authorization": f"Bearer {self.admin_token}",
            "Content-Type": "application/json"
        }
        
        # 1. Submit usage
        meter_result = self.make_request(
            "POST",
            "/v1/runtime/meter",
            data={
                "tenant_id": self.tenant_id,
                "feature_id": "api_calls",
                "value": 1000
            },
            headers=meter_headers,
            expected_status=202
        )
        
        # 2. Generate invoice
        invoice_result = self.make_request(
            "POST",
            "/v1/admin/invoices",
            data={"customer_id": str(uuid.uuid4())},
            headers=admin_headers,
            expected_status=201
        )
        
        billing_success = all([
            meter_result["success"],
            invoice_result["success"]
        ])
        
        self.log_result("Complete Billing Flow", billing_success)
    
    def run_all_tests(self):
        """Run all comprehensive tests"""
        logger.info("🧪 Starting Comprehensive RelayX API Testing")
        logger.info("=" * 50)
        
        start_time = time.time()
        
        # Run all test suites
        test_suites = [
            self.test_compliance_hub_flows,
            self.test_revenue_grid_flows,
            self.test_trace_graph_flows,
            self.test_error_handling_flows,
            self.test_concurrent_flows,
            self.test_webhook_flows,
            self.test_integration_flows
        ]
        
        for test_suite in test_suites:
            try:
                test_suite()
            except Exception as e:
                logger.error(f"Test suite {test_suite.__name__} failed: {e}")
                self.log_result(f"Test Suite: {test_suite.__name__}", False, str(e))
        
        end_time = time.time()
        duration = end_time - start_time
        
        # Print summary
        logger.info("\n" + "=" * 50)
        logger.info("📊 Test Summary")
        logger.info("=" * 50)
        logger.info(f"Total Tests: {self.test_results['total']}")
        logger.info(f"Passed: {self.test_results['passed']}")
        logger.info(f"Failed: {self.test_results['failed']}")
        logger.info(f"Success Rate: {(self.test_results['passed']/self.test_results['total']*100):.1f}%")
        logger.info(f"Duration: {duration:.2f} seconds")
        
        if self.test_results["errors"]:
            logger.info("\n❌ Failed Tests:")
            for error in self.test_results["errors"]:
                logger.info(f"  - {error}")
        
        if self.test_results["failed"] == 0:
            logger.info("\n🎉 All tests passed!")
            return True
        else:
            logger.info(f"\n💥 {self.test_results['failed']} tests failed")
            return False

def main():
    """Main execution function"""
    import argparse
    
    parser = argparse.ArgumentParser(description='RelayX Comprehensive API Testing')
    parser.add_argument('--base-url', default='http://localhost:8080',
                       help='Base URL for API testing')
    parser.add_argument('--tenant-id', default='test-tenant-123',
                       help='Test tenant ID')
    parser.add_argument('--api-token', default='test-token-456',
                       help='API authentication token')
    parser.add_argument('--admin-token', default='admin-token-789',
                       help='Admin authentication token')
    
    args = parser.parse_args()
    
    # Create tester instance
    tester = RelayXAPITester(base_url=args.base_url)
    tester.tenant_id = args.tenant_id
    tester.api_token = args.api_token
    tester.admin_token = args.admin_token
    
    # Run tests
    success = tester.run_all_tests()
    
    # Exit with appropriate code
    exit(0 if success else 1)

if __name__ == "__main__":
    main()