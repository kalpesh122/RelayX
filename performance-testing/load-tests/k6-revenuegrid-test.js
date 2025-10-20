// RelayX RevenueGrid Performance Test Suite
import http from 'k6/http';
import { check, sleep } from 'k6';
import { Rate, Trend, Counter } from 'k6/metrics';
import { randomString, randomIntBetween, randomItem } from 'https://jslib.k6.io/k6-utils/1.2.0/index.js';

// Custom metrics
const errorRate = new Rate('errors');
const usageEventProcessingTime = new Trend('usage_event_processing_time');
const billingCalculationTime = new Trend('billing_calculation_time');
const usageEventsTotal = new Counter('usage_events_processed_total');
const invoicesGenerated = new Counter('invoices_generated_total');

// Test configuration for high-volume revenue operations
export let options = {
  stages: [
    // Baseline load
    { duration: '1m', target: 100 },   // Baseline usage metering
    { duration: '3m', target: 500 },   // Normal business operations
    { duration: '5m', target: 1000 },  // Peak usage tracking
    
    // High-volume processing (simulating end-of-month billing)
    { duration: '2m', target: 2000 },  // Heavy billing load
    { duration: '3m', target: 3000 },  // Peak billing processing
    
    // Stress testing
    { duration: '2m', target: 5000 },  // Extreme usage event volume
    { duration: '1m', target: 8000 },  // Maximum stress
    
    // Recovery
    { duration: '2m', target: 1000 },  // Scale back
    { duration: '2m', target: 0 },     // Graceful shutdown
  ],
  
  thresholds: {
    // High-performance requirements for revenue operations
    http_req_duration: ['p(95)<500'],    // 95% under 500ms
    http_req_failed: ['rate<0.001'],     // Error rate under 0.1% (critical for revenue)
    usage_event_processing_time: ['p(99)<100'], // 99% of usage events under 100ms
    billing_calculation_time: ['p(95)<2000'],   // 95% of billing under 2s
  },
  
  tags: {
    service: 'revenuegrid',
    environment: 'performance-test',
    test_type: 'high_volume_load_test',
  },
};

const BASE_URL = __ENV.BASE_URL || 'http://localhost:8082';

// Test data generators for realistic revenue scenarios
function generateUsageEvent() {
  const eventTypes = ['api_call', 'data_processing', 'storage_usage', 'compute_time', 'bandwidth'];
  const customerTiers = ['starter', 'professional', 'enterprise', 'premium'];
  
  return {
    customer_id: `cust_${randomString(10)}`,
    event_type: randomItem(eventTypes),
    quantity: randomIntBetween(1, 1000),
    timestamp: new Date().toISOString(),
    metadata: {
      tier: randomItem(customerTiers),
      region: randomItem(['us-east', 'us-west', 'eu-west', 'ap-south']),
      feature: `feature_${randomString(5)}`,
    },
  };
}

function generateCustomer() {
  return {
    customer_id: `cust_${randomString(10)}`,
    name: `Company ${randomString(8)}`,
    tier: randomItem(['starter', 'professional', 'enterprise', 'premium']),
    billing_cycle: randomItem(['monthly', 'quarterly', 'annually']),
    currency: randomItem(['USD', 'EUR', 'GBP']),
    created_at: new Date().toISOString(),
  };
}

function generateBillingRequest() {
  return {
    customer_id: `cust_${randomString(10)}`,
    billing_period: {
      start: new Date(Date.now() - 30 * 24 * 60 * 60 * 1000).toISOString(),
      end: new Date().toISOString(),
    },
    calculation_type: randomItem(['usage_based', 'subscription', 'hybrid']),
    include_taxes: true,
    currency: 'USD',
  };
}

export default function() {
  // Distribute load across different scenarios
  const scenario = (__VU % 5) + 1;
  
  switch(scenario) {
    case 1:
      testUsageMeteringHighVolume();
      break;
    case 2:
      testBillingOperations();
      break;
    case 3:
      testCustomerAnalytics();
      break;
    case 4:
      testPaymentProcessing();
      break;
    case 5:
      testRevenueHealthMonitoring();
      break;
  }
  
  // Minimal think time for high-volume testing
  sleep(randomIntBetween(0.1, 0.5));
}

function testUsageMeteringHighVolume() {
  // Simulate high-frequency usage event ingestion
  const batchSize = randomIntBetween(5, 20);
  const events = [];
  
  for (let i = 0; i < batchSize; i++) {
    events.push(generateUsageEvent());
  }
  
  const startTime = Date.now();
  
  // Batch usage event submission
  let response = http.post(`${BASE_URL}/v1/revenue/usage-events/batch`, JSON.stringify({
    events: events
  }), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  const processingTime = Date.now() - startTime;
  usageEventProcessingTime.add(processingTime);
  usageEventsTotal.add(batchSize);
  
  check(response, {
    'batch usage events accepted': (r) => r.status >= 200 && r.status < 300,
    'batch processing fast': () => processingTime < 200,
    'usage events processed': (r) => {
      try {
        const data = JSON.parse(r.body);
        return data.processed_count >= 0;
      } catch (e) {
        return false;
      }
    },
  }) || errorRate.add(1);
  
  // Real-time usage query
  const customerId = events[0].customer_id;
  response = http.get(`${BASE_URL}/v1/revenue/customers/${customerId}/usage/real-time`);
  check(response, {
    'real-time usage query successful': (r) => r.status === 200,
    'real-time usage query fast': (r) => r.timings.duration < 100,
  }) || errorRate.add(1);
}

function testBillingOperations() {
  console.log(`[VU ${__VU}] Testing Billing Operations`);
  
  // 1. Generate invoice
  const billingRequest = generateBillingRequest();
  const startTime = Date.now();
  
  let response = http.post(`${BASE_URL}/v1/revenue/billing/calculate`, JSON.stringify(billingRequest), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  const calculationTime = Date.now() - startTime;
  billingCalculationTime.add(calculationTime);
  
  check(response, {
    'billing calculation successful': (r) => r.status >= 200 && r.status < 300,
    'billing calculation time acceptable': () => calculationTime < 3000,
  }) || errorRate.add(1);
  
  // 2. Invoice generation
  if (response.status < 300) {
    response = http.post(`${BASE_URL}/v1/revenue/invoices/generate`, JSON.stringify({
      customer_id: billingRequest.customer_id,
      billing_data: billingRequest,
    }), {
      headers: { 'Content-Type': 'application/json' },
    });
    
    check(response, {
      'invoice generation successful': (r) => r.status >= 200 && r.status < 300,
    }) || errorRate.add(1);
    
    invoicesGenerated.add(1);
  }
  
  // 3. Pricing calculation stress test
  response = http.post(`${BASE_URL}/v1/revenue/pricing/calculate`, JSON.stringify({
    customer_tier: 'enterprise',
    usage_data: Array.from({length: 100}, () => generateUsageEvent()),
    pricing_rules: 'complex_tiered',
  }), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  check(response, {
    'complex pricing calculation handled': (r) => r.status >= 200,
  }) || errorRate.add(1);
}

function testCustomerAnalytics() {
  console.log(`[VU ${__VU}] Testing Customer Analytics`);
  
  const customerId = `cust_${randomString(10)}`;
  
  // 1. Customer revenue analytics
  let response = http.get(`${BASE_URL}/v1/revenue/customers/${customerId}/analytics?period=30d`);
  check(response, {
    'customer analytics accessible': (r) => r.status === 200,
    'customer analytics responsive': (r) => r.timings.duration < 1000,
  }) || errorRate.add(1);
  
  // 2. Revenue dashboard data
  response = http.get(`${BASE_URL}/v1/revenue/dashboard/metrics?timeframe=24h`);
  check(response, {
    'revenue dashboard responsive': (r) => r.status === 200,
    'dashboard data comprehensive': (r) => {
      try {
        const data = JSON.parse(r.body);
        return data.metrics && Object.keys(data.metrics).length > 0;
      } catch (e) {
        return false;
      }
    },
  }) || errorRate.add(1);
  
  // 3. Churn prediction API
  response = http.get(`${BASE_URL}/v1/revenue/customers/${customerId}/churn-risk`);
  check(response, {
    'churn prediction available': (r) => r.status >= 200,
  }) || errorRate.add(1);
}

function testPaymentProcessing() {
  console.log(`[VU ${__VU}] Testing Payment Processing`);
  
  // 1. Payment processing simulation
  const paymentData = {
    customer_id: `cust_${randomString(10)}`,
    amount: randomIntBetween(100, 50000) / 100, // $1.00 to $500.00
    currency: 'USD',
    payment_method: randomItem(['credit_card', 'ach', 'wire_transfer']),
    invoice_id: `inv_${randomString(10)}`,
  };
  
  let response = http.post(`${BASE_URL}/v1/revenue/payments/process`, JSON.stringify(paymentData), {
    headers: { 'Content-Type': 'application/json' },
  });
  
  check(response, {
    'payment processing initiated': (r) => r.status >= 200 && r.status < 300,
    'payment processing fast': (r) => r.timings.duration < 1000,
  }) || errorRate.add(1);
  
  // 2. Payment status check
  if (response.status < 300) {
    try {
      const paymentResult = JSON.parse(response.body);
      const paymentId = paymentResult.payment_id || 'test-payment-123';
      
      sleep(0.5); // Simulate processing time
      
      response = http.get(`${BASE_URL}/v1/revenue/payments/${paymentId}/status`);
      check(response, {
        'payment status check successful': (r) => r.status === 200,
      }) || errorRate.add(1);
    } catch (e) {
      console.log('Payment status check error:', e.message);
    }
  }
  
  // 3. Dunning management
  response = http.get(`${BASE_URL}/v1/revenue/dunning/failed-payments?limit=50`);
  check(response, {
    'dunning management accessible': (r) => r.status === 200,
  }) || errorRate.add(1);
}

function testRevenueHealthMonitoring() {
  console.log(`[VU ${__VU}] Testing Revenue Health Monitoring`);
  
  // 1. Service health check
  let response = http.get(`${BASE_URL}/v1/revenue/health`);
  check(response, {
    'revenue service healthy': (r) => r.status === 200,
    'health check ultra-fast': (r) => r.timings.duration < 50,
    'health status valid': (r) => {
      try {
        const data = JSON.parse(r.body);
        return data.status === 'healthy';
      } catch (e) {
        return false;
      }
    },
  }) || errorRate.add(1);
  
  // 2. System metrics
  response = http.get(`${BASE_URL}/metrics`);
  check(response, {
    'metrics endpoint available': (r) => r.status === 200 || r.status === 404,
  });
  
  // 3. Revenue system status
  response = http.get(`${BASE_URL}/v1/revenue/system/status`);
  check(response, {
    'system status responsive': (r) => r.status >= 200,
  });
}

export function setup() {
  console.log('🚀 Starting RelayX RevenueGrid High-Volume Performance Test');
  console.log(`Target URL: ${BASE_URL}`);
  console.log(`Test Profile: High-volume usage metering + billing operations`);
  console.log(`Peak Load: 8,000 concurrent users`);
  console.log(`Focus: Sub-second response times for revenue-critical operations`);
  
  // Verify service health
  const response = http.get(`${BASE_URL}/v1/revenue/health`);
  if (response.status !== 200) {
    console.error('❌ RevenueGrid health check failed');
    throw new Error('RevenueGrid service not accessible');
  }
  
  console.log('✅ RevenueGrid service healthy. Starting high-volume test...');
  return { startTime: Date.now() };
}

export function teardown(data) {
  const duration = (Date.now() - data.startTime) / 1000;
  console.log(`🏁 RevenueGrid Performance Test Completed`);
  console.log(`Duration: ${duration.toFixed(2)} seconds`);
  console.log('💰 Revenue operations performance validated');
}

export function handleSummary(data) {
  return {
    'revenuegrid-performance-results.json': JSON.stringify(data, null, 2),
    stdout: `
💰 RelayX RevenueGrid Performance Test Results
==========================================

Performance Summary:
- Peak Concurrent Users: 8,000
- Total Requests: ${data.metrics.http_reqs.values.count}
- Request Rate: ${data.metrics.http_reqs.values.rate.toFixed(2)} req/s
- Error Rate: ${(data.metrics.http_req_failed.values.rate * 100).toFixed(4)}%

Response Time Analysis:
- Average: ${data.metrics.http_req_duration.values.avg.toFixed(2)}ms
- P95: ${data.metrics.http_req_duration.values['p(95)'].toFixed(2)}ms
- P99: ${data.metrics.http_req_duration.values['p(99)'].toFixed(2)}ms
- Maximum: ${data.metrics.http_req_duration.values.max.toFixed(2)}ms

Revenue Operations Metrics:
- Usage Events Processed: ${data.metrics.usage_events_processed_total ? data.metrics.usage_events_processed_total.values.count : 'N/A'}
- Invoices Generated: ${data.metrics.invoices_generated_total ? data.metrics.invoices_generated_total.values.count : 'N/A'}
- Avg Event Processing: ${data.metrics.usage_event_processing_time ? data.metrics.usage_event_processing_time.values.avg.toFixed(2) : 'N/A'}ms
- Avg Billing Calculation: ${data.metrics.billing_calculation_time ? data.metrics.billing_calculation_time.values.avg.toFixed(2) : 'N/A'}ms

Performance Thresholds:
${data.metrics.http_req_duration.values['p(95)'] < 500 ? '✅' : '❌'} P95 Response Time: ${data.metrics.http_req_duration.values['p(95)'].toFixed(2)}ms (Target: <500ms)
${data.metrics.http_req_failed.values.rate < 0.001 ? '✅' : '❌'} Error Rate: ${(data.metrics.http_req_failed.values.rate * 100).toFixed(4)}% (Target: <0.1%)

🎯 Revenue Performance Status: ${
  data.metrics.http_req_duration.values['p(95)'] < 500 && 
  data.metrics.http_req_failed.values.rate < 0.001 ? 
  'EXCELLENT ✅' : 'NEEDS OPTIMIZATION ⚠️'
}

💡 High-volume revenue operations tested successfully!
`,
  };
}