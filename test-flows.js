#!/usr/bin/env node

/**
 * Comprehensive RelayX API Flow Testing
 * Tests all user flows, webhooks, and integrations with performance metrics
 */

const axios = require('axios');
const crypto = require('crypto');
const { performance } = require('perf_hooks');

class RelayXAPITester {
    constructor(baseUrl = 'http://localhost:8080') {
        this.baseUrl = baseUrl;
        this.tenantId = 'test-tenant-123';
        this.apiToken = 'test-token-456';
        this.adminToken = 'admin-token-789';
        this.hmacSecret = 'test-hmac-secret-for-api-auth';
        
        this.results = {
            total: 0,
            passed: 0,
            failed: 0,
            errors: [],
            performance: {}
        };
        
        // Configure axios
        this.client = axios.create({
            baseURL: baseUrl,
            timeout: 30000,
            validateStatus: () => true // Don't throw on HTTP errors
        });
    }
    
    log(message, type = 'info') {
        const timestamp = new Date().toISOString();
        const prefix = {
            info: '📝',
            success: '✅',
            error: '❌',
            warning: '⚠️'
        }[type] || '📝';
        
        console.log(`${prefix} [${timestamp}] ${message}`);
    }
    
    logResult(testName, success, details = '', duration = 0) {
        this.results.total++;
        if (success) {
            this.results.passed++;
            this.log(`${testName} ${duration > 0 ? `(${duration}ms)` : ''}`, 'success');
        } else {
            this.results.failed++;
            this.results.errors.push(`${testName}: ${details}`);
            this.log(`${testName}: ${details}`, 'error');
        }
        
        if (duration > 0) {
            this.results.performance[testName] = duration;
        }
    }
    
    generateHMACHeaders(body = '') {
        const timestamp = Math.floor(Date.now() / 1000).toString();
        const message = timestamp + body;
        const signature = crypto
            .createHmac('sha256', this.hmacSecret)
            .update(message)
            .digest('hex');
        
        return {
            'Authorization': `Bearer ${this.apiToken}`,
            'X-Timestamp': timestamp,
            'X-Signature': signature,
            'Content-Type': 'application/json'
        };
    }
    
    async makeRequest(method, endpoint, data = null, headers = {}, expectedStatus = 200) {
        const startTime = performance.now();
        
        try {
            const config = {
                method,
                url: endpoint,
                headers,
                ...(data && { data })
            };
            
            const response = await this.client.request(config);
            const duration = Math.round(performance.now() - startTime);
            
            return {
                statusCode: response.status,
                data: response.data,
                success: response.status === expectedStatus,
                duration
            };
        } catch (error) {
            const duration = Math.round(performance.now() - startTime);
            return {
                statusCode: 0,
                data: error.message,
                success: false,
                duration
            };
        }
    }
    
    async testComplianceHubFlows() {
        this.log('🔍 Testing ComplianceHub Flows', 'info');
        
        // Health checks
        let result = await this.makeRequest('GET', '/health');
        this.logResult('ComplianceHub Health Check', result.success, '', result.duration);
        
        result = await this.makeRequest('GET', '/ready');
        this.logResult('ComplianceHub Ready Check', result.success, '', result.duration);
        
        const headers = this.generateHMACHeaders();
        
        // Framework management flow
        result = await this.makeRequest(
            'GET',
            `/v1/compliance/frameworks?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        this.logResult('Get Compliance Frameworks', result.success, '', result.duration);
        
        // Controls flow
        result = await this.makeRequest(
            'GET',
            `/v1/compliance/controls?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        this.logResult('Get All Controls', result.success, '', result.duration);
        
        // Control execution
        result = await this.makeRequest(
            'POST',
            `/v1/compliance/controls/access_control/run?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        this.logResult('Execute Access Control', result.success, '', result.duration);
        
        // Policy management
        const policyData = {
            json: { rules: [{ action: 'allow', resource: '*' }] },
            active: true
        };
        
        result = await this.makeRequest(
            'PUT',
            `/v1/compliance/policies/pol_123?tenant_id=${this.tenantId}`,
            policyData,
            headers
        );
        this.logResult('Update Compliance Policy', result.success, '', result.duration);
        
        // Preflight evaluation
        const preflightData = {
            policy_id: 'pol_123',
            context: { environment: 'production' }
        };
        
        result = await this.makeRequest(
            'POST',
            `/v1/compliance/preflight?tenant_id=${this.tenantId}`,
            preflightData,
            headers
        );
        this.logResult('Preflight Policy Evaluation', result.success, '', result.duration);
        
        // Audit pack generation
        const auditData = {
            framework: 'soc2',
            since: '2024-01-01T00:00:00Z',
            until: '2024-03-31T23:59:59Z'
        };
        
        result = await this.makeRequest(
            'POST',
            `/v1/compliance/audit-packs?tenant_id=${this.tenantId}`,
            auditData,
            headers,
            201
        );
        this.logResult('Generate Audit Pack', result.success, '', result.duration);
        
        // Auditor session management
        const sessionData = {
            scope: ['frameworks', 'controls'],
            expires_at: new Date(Date.now() + 2 * 60 * 60 * 1000).toISOString()
        };
        
        result = await this.makeRequest(
            'POST',
            `/v1/compliance/auditors/sessions?tenant_id=${this.tenantId}`,
            sessionData,
            headers,
            201
        );
        this.logResult('Create Auditor Session', result.success, '', result.duration);
    }
    
    async testRevenueGridFlows() {
        this.log('💰 Testing RevenueGrid Flows', 'info');
        
        const headers = {
            'Authorization': `Bearer ${this.apiToken}`,
            'X-Tenant-ID': this.tenantId,
            'Content-Type': 'application/json'
        };
        
        const adminHeaders = {
            'Authorization': `Bearer ${this.adminToken}`,
            'Content-Type': 'application/json'
        };
        
        // Usage metering
        const meterData = {
            tenant_id: this.tenantId,
            feature_id: 'api_calls',
            metric_id: 'requests',
            value: 100,
            timestamp: new Date().toISOString(),
            metadata: { endpoint: '/api/test' }
        };
        
        let result = await this.makeRequest(
            'POST',
            '/v1/runtime/meter',
            meterData,
            headers,
            202
        );
        this.logResult('Submit Usage Meter Event', result.success, '', result.duration);
        
        // Usage retrieval
        result = await this.makeRequest(
            'GET',
            '/v1/runtime/usage',
            null,
            headers
        );
        this.logResult('Get Usage Data', result.success, '', result.duration);
        
        // Entitlement check
        const entitlementData = {
            tenant_id: this.tenantId,
            feature_id: 'api_calls',
            requested_usage: 50
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/runtime/entitlements/check',
            entitlementData,
            headers
        );
        this.logResult('Check Usage Entitlement', result.success, '', result.duration);
        
        // Quote generation
        const quoteData = {
            tenant_id: this.tenantId,
            features: [
                {
                    feature_id: 'api_calls',
                    quantity: 10000
                }
            ]
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/runtime/quotes',
            quoteData,
            headers
        );
        this.logResult('Generate Pricing Quote', result.success, '', result.duration);
        
        // Invoice management
        const customerUuid = crypto.randomUUID();
        const invoiceData = {
            customer_id: customerUuid
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/admin/invoices',
            invoiceData,
            adminHeaders,
            201
        );
        this.logResult('Create Customer Invoice', result.success, '', result.duration);
        
        // Payment processing
        const paymentData = {
            invoice_id: customerUuid,
            gateway: 'stripe'
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/admin/payments',
            paymentData,
            adminHeaders,
            201
        );
        this.logResult('Create Payment', result.success, '', result.duration);
        
        // Webhook simulation
        const webhookData = {
            type: 'payment_intent.succeeded',
            data: {
                object: {
                    id: 'pi_test_123',
                    amount: 10000,
                    currency: 'usd'
                }
            }
        };
        
        const webhookHeaders = {
            'Stripe-Signature': 'test_signature',
            'Content-Type': 'application/json'
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/admin/webhooks/stripe',
            webhookData,
            webhookHeaders
        );
        this.logResult('Process Stripe Webhook', result.success, '', result.duration);
    }
    
    async testTraceGraphFlows() {
        this.log('🔍 Testing TraceGraph Flows', 'info');
        
        const headers = {
            'Authorization': `Bearer ${this.apiToken}`,
            'X-Tenant-ID': this.tenantId,
            'Content-Type': 'application/json'
        };
        
        // Identity lineage lookup
        const lookupData = {
            identity: {
                kind: 'email',
                value: 'user@example.com'
            },
            since: '2024-01-01T00:00:00Z',
            until: '2024-01-31T23:59:59Z'
        };
        
        let result = await this.makeRequest(
            'POST',
            '/v1/trace/lookup',
            lookupData,
            headers
        );
        this.logResult('Identity Lineage Lookup', result.success, '', result.duration);
        
        // Field mapping
        const fieldmapData = {
            path: 'user.email',
            since: '2024-01-01T00:00:00Z',
            until: '2024-01-31T23:59:59Z'
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/trace/field-map',
            fieldmapData,
            headers
        );
        this.logResult('Field Mapping Query', result.success, '', result.duration);
        
        // Erasure campaign - dry run
        const dryRunData = {
            identity: {
                kind: 'email',
                value: 'user@example.com'
            },
            dry_run: true,
            since: '2024-01-01T00:00:00Z'
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/trace/erasure-campaigns',
            dryRunData,
            headers
        );
        this.logResult('Create Dry Run Erasure Campaign', result.success, '', result.duration);
        
        // Real erasure campaign
        const campaignData = {
            identity: {
                kind: 'email',
                value: 'user@example.com'
            },
            dry_run: false
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/trace/erasure-campaigns',
            campaignData,
            headers,
            201
        );
        this.logResult('Create Real Erasure Campaign', result.success, '', result.duration);
        
        // Vendor management
        const vendorData = {
            vendor_id: 'salesforce',
            name: 'Salesforce CRM',
            erasure_api_kind: 'rest',
            auth_config: {
                type: 'oauth2',
                client_id: 'sf_client_123'
            }
        };
        
        result = await this.makeRequest(
            'POST',
            '/v1/trace/vendors',
            vendorData,
            headers,
            201
        );
        this.logResult('Create Vendor Registration', result.success, '', result.duration);
        
        result = await this.makeRequest(
            'GET',
            '/v1/trace/vendors',
            null,
            headers
        );
        this.logResult('List Registered Vendors', result.success, '', result.duration);
        
        // Retention policy
        const retentionData = {
            path: 'user.email',
            keep_days: 365,
            action: 'delete'
        };
        
        result = await this.makeRequest(
            'PUT',
            '/v1/trace/retention',
            retentionData,
            headers
        );
        this.logResult('Update Retention Policy', result.success, '', result.duration);
    }
    
    async testErrorHandlingFlows() {
        this.log('🚨 Testing Error Handling Flows', 'info');
        
        // Missing authentication
        let result = await this.makeRequest(
            'GET',
            '/v1/compliance/frameworks',
            null,
            {},
            401
        );
        this.logResult('Missing Authentication', result.success, '', result.duration);
        
        // Invalid token
        const invalidHeaders = { 'Authorization': 'Bearer invalid_token' };
        result = await this.makeRequest(
            'GET',
            '/v1/compliance/frameworks',
            null,
            invalidHeaders,
            401
        );
        this.logResult('Invalid Token', result.success, '', result.duration);
        
        // Missing required parameters
        const headers = this.generateHMACHeaders();
        result = await this.makeRequest(
            'GET',
            '/v1/compliance/controls',
            null,
            headers,
            400
        );
        this.logResult('Missing Required Parameter', result.success, '', result.duration);
        
        // Non-existent resources
        result = await this.makeRequest(
            'GET',
            '/v1/compliance/evidence/nonexistent',
            null,
            headers,
            404
        );
        this.logResult('Non-existent Resource', result.success, '', result.duration);
    }
    
    async testConcurrentFlows() {
        this.log('⚡ Testing Concurrent Flows', 'info');
        
        const concurrentRequests = 10;
        const headers = this.generateHMACHeaders();
        
        const makeRequest = () => this.makeRequest(
            'GET',
            `/v1/compliance/frameworks?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        
        const startTime = performance.now();
        const promises = Array(concurrentRequests).fill().map(() => makeRequest());
        const results = await Promise.all(promises);
        const duration = Math.round(performance.now() - startTime);
        
        const successfulRequests = results.filter(r => r.success).length;
        
        this.logResult(
            `Concurrent Requests (${successfulRequests}/${concurrentRequests})`,
            successfulRequests >= 8, // Allow some failures
            '',
            duration
        );
    }
    
    async testWebhookFlows() {
        this.log('🔗 Testing Webhook Flows', 'info');
        
        const webhookScenarios = [
            {
                name: 'Stripe Payment Webhook',
                endpoint: '/v1/admin/webhooks/stripe',
                data: {
                    type: 'payment_intent.succeeded',
                    data: { object: { id: 'pi_123', status: 'succeeded' } }
                },
                headers: { 'Stripe-Signature': 'valid_signature' }
            },
            {
                name: 'Razorpay Payment Webhook',
                endpoint: '/v1/admin/webhooks/razorpay',
                data: {
                    event: 'payment.captured',
                    payload: { payment: { id: 'pay_123' } }
                },
                headers: { 'X-Razorpay-Signature': 'valid_signature' }
            },
            {
                name: 'Invalid Gateway Webhook',
                endpoint: '/v1/admin/webhooks/unknown',
                data: { test: 'data' },
                headers: {},
                expectedStatus: 400
            }
        ];
        
        for (const scenario of webhookScenarios) {
            const expectedStatus = scenario.expectedStatus || 200;
            const result = await this.makeRequest(
                'POST',
                scenario.endpoint,
                scenario.data,
                scenario.headers,
                expectedStatus
            );
            this.logResult(scenario.name, result.success, '', result.duration);
        }
    }
    
    async testIntegrationFlows() {
        this.log('🔄 Testing Integration Flows', 'info');
        
        // Complete compliance audit flow
        const headers = this.generateHMACHeaders();
        
        const startTime = performance.now();
        
        // 1. Get frameworks
        const frameworksResult = await this.makeRequest(
            'GET',
            `/v1/compliance/frameworks?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        
        // 2. Run controls
        const controlResult = await this.makeRequest(
            'POST',
            `/v1/compliance/controls/access_control/run?tenant_id=${this.tenantId}`,
            null,
            headers
        );
        
        // 3. Generate audit pack
        const auditData = {
            framework: 'soc2',
            since: '2024-01-01T00:00:00Z',
            until: '2024-03-31T23:59:59Z'
        };
        
        const auditResult = await this.makeRequest(
            'POST',
            `/v1/compliance/audit-packs?tenant_id=${this.tenantId}`,
            auditData,
            headers,
            201
        );
        
        const duration = Math.round(performance.now() - startTime);
        
        const integrationSuccess = [
            frameworksResult.success,
            controlResult.success,
            auditResult.success
        ].every(Boolean);
        
        this.logResult('Complete Compliance Audit Flow', integrationSuccess, '', duration);
    }
    
    async runLoadTest() {
        this.log('📈 Running Load Test', 'info');
        
        const totalRequests = 100;
        const concurrentUsers = 10;
        const requestsPerUser = totalRequests / concurrentUsers;
        
        const headers = this.generateHMACHeaders();
        
        const makeUserRequests = async () => {
            const results = [];
            for (let i = 0; i < requestsPerUser; i++) {
                const result = await this.makeRequest(
                    'GET',
                    '/health'
                );
                results.push(result);
            }
            return results;
        };
        
        const startTime = performance.now();
        const userPromises = Array(concurrentUsers).fill().map(() => makeUserRequests());
        const allResults = await Promise.all(userPromises);
        const duration = Math.round(performance.now() - startTime);
        
        const flatResults = allResults.flat();
        const successfulRequests = flatResults.filter(r => r.success).length;
        const avgResponseTime = flatResults.reduce((sum, r) => sum + r.duration, 0) / flatResults.length;
        const requestsPerSecond = Math.round((totalRequests / duration) * 1000);
        
        this.log(`Load Test Results: ${successfulRequests}/${totalRequests} successful`, 'info');
        this.log(`Average Response Time: ${Math.round(avgResponseTime)}ms`, 'info');
        this.log(`Requests Per Second: ${requestsPerSecond}`, 'info');
        
        this.logResult(
            `Load Test (${successfulRequests}/${totalRequests}, ${requestsPerSecond} req/s)`,
            successfulRequests >= totalRequests * 0.95, // 95% success rate
            '',
            duration
        );
    }
    
    async runAllTests() {
        this.log('🧪 Starting Comprehensive RelayX API Testing', 'info');
        this.log('='.repeat(50), 'info');
        
        const startTime = performance.now();
        
        const testSuites = [
            this.testComplianceHubFlows,
            this.testRevenueGridFlows,
            this.testTraceGraphFlows,
            this.testErrorHandlingFlows,
            this.testConcurrentFlows,
            this.testWebhookFlows,
            this.testIntegrationFlows
        ];
        
        for (const testSuite of testSuites) {
            try {
                await testSuite.call(this);
            } catch (error) {
                this.logResult(`Test Suite: ${testSuite.name}`, false, error.message);
            }
        }
        
        // Run load test separately
        await this.runLoadTest();
        
        const endTime = performance.now();
        const duration = Math.round(endTime - startTime);
        
        // Print summary
        console.log('\n' + '='.repeat(50));
        this.log('📊 Test Summary', 'info');
        console.log('='.repeat(50));
        console.log(`Total Tests: ${this.results.total}`);
        console.log(`Passed: ${this.results.passed}`);
        console.log(`Failed: ${this.results.failed}`);
        console.log(`Success Rate: ${((this.results.passed/this.results.total)*100).toFixed(1)}%`);
        console.log(`Total Duration: ${duration}ms`);
        
        // Performance analysis
        if (Object.keys(this.results.performance).length > 0) {
            console.log('\n📈 Performance Metrics:');
            const times = Object.values(this.results.performance);
            const avgTime = times.reduce((a, b) => a + b, 0) / times.length;
            const maxTime = Math.max(...times);
            const minTime = Math.min(...times);
            
            console.log(`Average Response Time: ${Math.round(avgTime)}ms`);
            console.log(`Fastest Response: ${minTime}ms`);
            console.log(`Slowest Response: ${maxTime}ms`);
        }
        
        if (this.results.errors.length > 0) {
            console.log('\n❌ Failed Tests:');
            this.results.errors.forEach(error => {
                console.log(`  - ${error}`);
            });
        }
        
        if (this.results.failed === 0) {
            this.log('All tests passed! 🎉', 'success');
            return true;
        } else {
            this.log(`${this.results.failed} tests failed`, 'error');
            return false;
        }
    }
}

// Main execution
async function main() {
    const args = process.argv.slice(2);
    const baseUrl = args.find(arg => arg.startsWith('--base-url='))?.split('=')[1] || 'http://localhost:8080';
    
    console.log('🚀 RelayX Comprehensive API Testing Suite');
    console.log(`📍 Testing against: ${baseUrl}`);
    console.log('');
    
    const tester = new RelayXAPITester(baseUrl);
    
    try {
        const success = await tester.runAllTests();
        process.exit(success ? 0 : 1);
    } catch (error) {
        console.error('Fatal error during testing:', error);
        process.exit(1);
    }
}

// Run if called directly
if (require.main === module) {
    main();
}

module.exports = RelayXAPITester;