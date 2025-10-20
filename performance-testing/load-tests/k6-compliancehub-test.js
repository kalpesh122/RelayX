// RelayX ComplianceHub Performance Test Suite
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate, Trend, Counter } from 'k6/metrics';
import { randomString, randomIntBetween } from 'https://jslib.k6.io/k6-utils/1.2.0/index.js';

// Custom metrics
const errorRate = new Rate('errors');
const complianceAssessmentDuration = new Trend('compliance_assessment_duration');
const evidenceUploadRate = new Counter('evidence_uploads_total');

// Test configuration
export let options = {
  stages: [
    // Ramp-up phase
    { duration: '2m', target: 50 },   // Gradual ramp-up to 50 users
    { duration: '5m', target: 100 },  // Scale to 100 users
    { duration: '10m', target: 200 }, // Scale to 200 users (steady state)
    
    // Stress testing phase
    { duration: '3m', target: 500 },  // Stress test with 500 users
    { duration: '2m', target: 1000 }, // Peak stress with 1000 users
    
    // Recovery phase
    { duration: '3m', target: 200 },  // Scale back down
    { duration: '2m', target: 0 },    // Graceful shutdown
  ],
  
  thresholds: {
    // Performance SLA requirements
    http_req_duration: ['p(95)<2000'], // 95% of requests under 2s
    http_req_failed: ['rate<0.01'],    // Error rate under 1%
    errors: ['rate<0.01'],
    compliance_assessment_duration: ['p(90)<30000'], // 90% of assessments under 30s
  },
  
  // Resource limits
  noVUConnectionReuse: false,
  userAgent: 'RelayX-LoadTest/1.0',
  
  // Tags for result analysis
  tags: {
    service: 'compliancehub',
    environment: 'performance-test',
    test_type: 'load_test',
  },
};

// Base URL configuration
const BASE_URL = __ENV.BASE_URL || 'http://localhost:8081';

// Test data generators
function generateFrameworkRequest() {
  return {
    name: `Framework_${randomString(8)}`,
    version: `v${randomIntBetween(1, 10)}.${randomIntBetween(0, 9)}`,
    type: ['SOC2', 'GDPR', 'HIPAA', 'PCI_DSS'][randomIntBetween(0, 3)],
    controls: randomIntBetween(50, 200),
  };
}

function generateEvidenceUpload() {
  const fileSizes = [1024, 5120, 10240, 51200, 102400]; // 1KB to 100KB
  return {
    filename: `evidence_${randomString(10)}.pdf`,
    size: fileSizes[randomIntBetween(0, fileSizes.length - 1)],
    type: 'application/pdf',
    content: randomString(1000), // Simulate file content
  };
}

// Main test function
export default function() {
  // Test scenario selection based on virtual user ID
  const scenario = (__VU % 4) + 1;
  
  switch(scenario) {
    case 1:
      testFrameworkOperations();
      break;
    case 2:
      testEvidenceCollection();
      break;
    case 3:
      testComplianceAssessment();
      break;
    case 4:
      testHealthAndMonitoring();
      break;
  }
  
  // Realistic user think time
  sleep(randomIntBetween(1, 3));
}

function testFrameworkOperations() {
  console.log(`[VU ${__VU}] Testing Framework Operations`);
  
  // 1. List all frameworks
  let response = http.get(`${BASE_URL}/v1/compliance/frameworks`);
  check(response, {
    'frameworks list status 200': (r) => r.status === 200,
    'frameworks list response time OK': (r) => r.timings.duration < 1000,
    'frameworks list has data': (r) => {
      try {
        const data = JSON.parse(r.body);
        return data.frameworks && data.frameworks.length > 0;
      } catch (e) {
        return false;
      }
    },
  }) || errorRate.add(1);
  
  // 2. Get specific framework details
  const frameworkId = 'soc2';
  response = http.get(`${BASE_URL}/v1/compliance/frameworks/${frameworkId}`);
  check(response, {
    'framework detail status 200': (r) => r.status === 200,
    'framework detail response time OK': (r) => r.timings.duration < 500,
  }) || errorRate.add(1);
  
  // 3. Create new framework (simulation)
  const newFramework = generateFrameworkRequest();
  response = http.post(`${BASE_URL}/v1/compliance/frameworks`, JSON.stringify(newFramework), {
    headers: { 'Content-Type': 'application/json' },
  });
  check(response, {
    'framework creation handled': (r) => r.status >= 200 && r.status < 300,
  }) || errorRate.add(1);
  
  sleep(0.5);
}

function testEvidenceCollection() {
  console.log(`[VU ${__VU}] Testing Evidence Collection`);
  
  // 1. Upload evidence file
  const evidence = generateEvidenceUpload();
  const startTime = Date.now();
  
  let response = http.post(`${BASE_URL}/v1/compliance/evidence`, JSON.stringify(evidence), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  const uploadDuration = Date.now() - startTime;
  evidenceUploadRate.add(1);
  
  check(response, {
    'evidence upload successful': (r) => r.status >= 200 && r.status < 300,
    'evidence upload time acceptable': () => uploadDuration < 5000,
  }) || errorRate.add(1);
  
  // 2. Validate evidence
  if (response.status < 300) {
    try {
      const uploadResult = JSON.parse(response.body);
      const uploadId = uploadResult.upload_id;
      
      response = http.get(`${BASE_URL}/v1/compliance/evidence/${uploadId}/validate`);
      check(response, {
        'evidence validation accessible': (r) => r.status === 200,
      }) || errorRate.add(1);
    } catch (e) {
      console.log('Evidence validation error:', e.message);
    }
  }
  
  sleep(1);
}

function testComplianceAssessment() {
  console.log(`[VU ${__VU}] Testing Compliance Assessment`);
  
  const assessmentStart = Date.now();
  
  // 1. Initiate compliance assessment
  const assessmentRequest = {
    framework_id: 'soc2',
    scope: 'full_assessment',
    priority: 'high',
    assessor: `assessor_${randomString(5)}`,
  };
  
  let response = http.post(`${BASE_URL}/v1/compliance/assessments`, JSON.stringify(assessmentRequest), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  check(response, {
    'assessment initiation successful': (r) => r.status >= 200 && r.status < 300,
  }) || errorRate.add(1);
  
  // 2. Check assessment status
  if (response.status < 300) {
    try {
      const assessmentResult = JSON.parse(response.body);
      const assessmentId = assessmentResult.assessment_id || 'test-assessment-123';
      
      // Simulate assessment processing time
      sleep(randomIntBetween(2, 5));
      
      response = http.get(`${BASE_URL}/v1/compliance/assessments/${assessmentId}/status`);
      check(response, {
        'assessment status check successful': (r) => r.status === 200,
      }) || errorRate.add(1);
      
      const assessmentDuration = Date.now() - assessmentStart;
      complianceAssessmentDuration.add(assessmentDuration);
      
    } catch (e) {
      console.log('Assessment status check error:', e.message);
    }
  }
  
  sleep(2);
}

function testHealthAndMonitoring() {
  console.log(`[VU ${__VU}] Testing Health and Monitoring`);
  
  // 1. Health check
  let response = http.get(`${BASE_URL}/v1/compliance/health`);
  check(response, {
    'health check successful': (r) => r.status === 200,
    'health check fast': (r) => r.timings.duration < 100,
    'health check returns healthy': (r) => {
      try {
        const data = JSON.parse(r.body);
        return data.status === 'healthy';
      } catch (e) {
        return false;
      }
    },
  }) || errorRate.add(1);
  
  // 2. Metrics endpoint
  response = http.get(`${BASE_URL}/metrics`);
  check(response, {
    'metrics endpoint accessible': (r) => r.status === 200 || r.status === 404, // 404 is acceptable if not implemented
  });
  
  // 3. Status endpoint
  response = http.get(`${BASE_URL}/v1/compliance/status`);
  check(response, {
    'status endpoint responsive': (r) => r.status >= 200,
  });
  
  sleep(0.1);
}

// Test lifecycle hooks
export function setup() {
  console.log('🚀 Starting RelayX ComplianceHub Performance Test');
  console.log(`Target URL: ${BASE_URL}`);
  console.log(`Test Duration: ~27 minutes`);
  console.log(`Max Concurrent Users: 1000`);
  
  // Verify service is accessible
  const response = http.get(`${BASE_URL}/v1/compliance/health`);
  if (response.status !== 200) {
    console.error('❌ Service health check failed. Aborting test.');
    throw new Error('Service not accessible');
  }
  
  console.log('✅ Service health check passed. Starting load test...');
  return { startTime: Date.now() };
}

export function teardown(data) {
  const duration = (Date.now() - data.startTime) / 1000;
  console.log(`🏁 ComplianceHub Performance Test Completed`);
  console.log(`Total Duration: ${duration.toFixed(2)} seconds`);
  console.log('📊 Check Grafana dashboards for detailed metrics');
}

// Handle test aborts
export function handleSummary(data) {
  return {
    'compliancehub-performance-results.json': JSON.stringify(data, null, 2),
    stdout: `
📊 RelayX ComplianceHub Performance Test Results
============================================

Request Metrics:
- Total Requests: ${data.metrics.http_reqs.values.count}
- Request Rate: ${data.metrics.http_reqs.values.rate.toFixed(2)} req/s
- Failed Requests: ${data.metrics.http_req_failed.values.rate.toFixed(4) * 100}%

Response Time Metrics:
- Average: ${data.metrics.http_req_duration.values.avg.toFixed(2)}ms
- P95: ${data.metrics.http_req_duration.values['p(95)'].toFixed(2)}ms
- P99: ${data.metrics.http_req_duration.values['p(99)'].toFixed(2)}ms

Custom Metrics:
- Evidence Uploads: ${data.metrics.evidence_uploads_total ? data.metrics.evidence_uploads_total.values.count : 'N/A'}
- Error Rate: ${data.metrics.errors ? (data.metrics.errors.values.rate * 100).toFixed(4) : 'N/A'}%

Performance Assessment:
${data.metrics.http_req_duration.values['p(95)'] < 2000 ? '✅' : '❌'} P95 Response Time: ${data.metrics.http_req_duration.values['p(95)'] < 2000 ? 'PASS' : 'FAIL'} (< 2s)
${data.metrics.http_req_failed.values.rate < 0.01 ? '✅' : '❌'} Error Rate: ${data.metrics.http_req_failed.values.rate < 0.01 ? 'PASS' : 'FAIL'} (< 1%)

🎯 Performance Test Status: ${
  data.metrics.http_req_duration.values['p(95)'] < 2000 && 
  data.metrics.http_req_failed.values.rate < 0.01 ? 
  'PASSED ✅' : 'FAILED ❌'
}
`,
  };
}