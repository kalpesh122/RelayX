# RelayX Platform Integration Guide

## Overview

This comprehensive guide provides developers, system integrators, and technical teams with everything needed to successfully integrate with the RelayX platform. Whether you're building custom applications, integrating existing systems, or creating workflow automations, this guide covers all integration patterns, best practices, and implementation examples.

## Integration Architecture Overview

### Platform Integration Model

```
┌─────────────────────────────────────────────────────────────┐
│                    External Systems                         │
│   CRM  │  ERP  │  ITSM │ Identity │ Payment │ Analytics    │
└─────────────────────────────────────────────────────────────┘
                                │
┌─────────────────────────────────────────────────────────────┐
│                    Integration Layer                        │
│                                                             │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐         │
│  │   RESTful   │  │   GraphQL   │  │  Webhooks   │         │
│  │    APIs     │  │   Gateway   │  │   Events    │         │
│  └─────────────┘  └─────────────┘  └─────────────┘         │
│                                                             │
│  ┌─────────────┐  ┌─────────────┐  ┌─────────────┐         │
│  │   Message   │  │   Stream    │  │   Batch     │         │
│  │   Queues    │  │ Processing  │  │    ETL      │         │
│  └─────────────┘  └─────────────┘  └─────────────┘         │
└─────────────────────────────────────────────────────────────┘
                                │
┌─────────────────────────────────────────────────────────────┐
│                    RelayX Platform                          │
│                                                             │
│  ComplianceHub │ RevenueGrid │ TraceGraph │ ContractGuard   │
│    TrustMesh   │             │            │                 │
└─────────────────────────────────────────────────────────────┘
```

## Authentication & Authorization

### API Authentication Methods

#### 1. API Key Authentication

**Basic API Key Usage**
```bash
# Using API key in header (recommended)
curl -X GET "https://api.relayx.com/v1/compliance/frameworks" \
  -H "X-API-Key: rxy_sk_1234567890abcdef" \
  -H "Content-Type: application/json"

# Using API key in Authorization header
curl -X GET "https://api.relayx.com/v1/compliance/frameworks" \
  -H "Authorization: Bearer rxy_sk_1234567890abcdef" \
  -H "Content-Type: application/json"
```

**Environment-Based Key Management**
```bash
# Development
export RELAYX_API_KEY="rxy_sk_dev_1234567890abcdef"

# Staging  
export RELAYX_API_KEY="rxy_sk_stage_1234567890abcdef"

# Production
export RELAYX_API_KEY="rxy_sk_prod_1234567890abcdef"
```

#### 2. OAuth 2.0 Integration

**OAuth 2.0 Flow Implementation**
```python
import requests
from urllib.parse import urlencode

class RelayXOAuthClient:
    def __init__(self, client_id, client_secret, redirect_uri):
        self.client_id = client_id
        self.client_secret = client_secret
        self.redirect_uri = redirect_uri
        self.base_url = "https://api.relayx.com"
        self.auth_url = "https://auth.relayx.com"
    
    def get_authorization_url(self, scopes=None):
        """Generate OAuth authorization URL"""
        params = {
            'response_type': 'code',
            'client_id': self.client_id,
            'redirect_uri': self.redirect_uri,
            'scope': ' '.join(scopes) if scopes else 'read write',
            'state': self.generate_state_token()
        }
        return f"{self.auth_url}/oauth/authorize?{urlencode(params)}"
    
    def exchange_code_for_token(self, authorization_code):
        """Exchange authorization code for access token"""
        token_data = {
            'grant_type': 'authorization_code',
            'client_id': self.client_id,
            'client_secret': self.client_secret,
            'code': authorization_code,
            'redirect_uri': self.redirect_uri
        }
        
        response = requests.post(
            f"{self.auth_url}/oauth/token",
            data=token_data,
            headers={'Content-Type': 'application/x-www-form-urlencoded'}
        )
        
        return response.json()
    
    def refresh_access_token(self, refresh_token):
        """Refresh expired access token"""
        refresh_data = {
            'grant_type': 'refresh_token',
            'refresh_token': refresh_token,
            'client_id': self.client_id,
            'client_secret': self.client_secret
        }
        
        response = requests.post(
            f"{self.auth_url}/oauth/token",
            data=refresh_data
        )
        
        return response.json()
```

#### 3. HMAC Signature Authentication

**HMAC Implementation for High-Security Integrations**
```python
import hmac
import hashlib
import base64
import time
import json

class RelayXHMACClient:
    def __init__(self, api_key, secret_key):
        self.api_key = api_key
        self.secret_key = secret_key
        self.base_url = "https://api.relayx.com"
    
    def generate_signature(self, method, path, body, timestamp):
        """Generate HMAC signature for request"""
        
        # Create canonical string
        canonical_string = f"{method}\n{path}\n{body}\n{timestamp}"
        
        # Generate HMAC signature
        signature = hmac.new(
            self.secret_key.encode('utf-8'),
            canonical_string.encode('utf-8'),
            hashlib.sha256
        ).hexdigest()
        
        return signature
    
    def make_authenticated_request(self, method, path, data=None):
        """Make authenticated request with HMAC signature"""
        
        timestamp = str(int(time.time()))
        body = json.dumps(data) if data else ""
        
        signature = self.generate_signature(method, path, body, timestamp)
        
        headers = {
            'X-API-Key': self.api_key,
            'X-Timestamp': timestamp,
            'X-Signature': signature,
            'Content-Type': 'application/json'
        }
        
        if method.upper() == 'GET':
            response = requests.get(f"{self.base_url}{path}", headers=headers)
        elif method.upper() == 'POST':
            response = requests.post(
                f"{self.base_url}{path}", 
                data=body, 
                headers=headers
            )
        elif method.upper() == 'PUT':
            response = requests.put(
                f"{self.base_url}{path}", 
                data=body, 
                headers=headers
            )
        elif method.upper() == 'DELETE':
            response = requests.delete(f"{self.base_url}{path}", headers=headers)
        
        return response
```

## RESTful API Integration

### Core API Patterns

#### 1. Resource Management Pattern

**Complete CRUD Operations Example**
```python
class RelayXAPIClient:
    def __init__(self, api_key, base_url="https://api.relayx.com"):
        self.api_key = api_key
        self.base_url = base_url
        self.session = requests.Session()
        self.session.headers.update({
            'X-API-Key': api_key,
            'Content-Type': 'application/json'
        })
    
    # ComplianceHub Integration
    def create_compliance_framework(self, framework_data):
        """Create a new compliance framework"""
        response = self.session.post(
            f"{self.base_url}/v1/compliance/frameworks",
            json=framework_data
        )
        return self.handle_response(response)
    
    def get_compliance_framework(self, framework_id):
        """Retrieve specific compliance framework"""
        response = self.session.get(
            f"{self.base_url}/v1/compliance/frameworks/{framework_id}"
        )
        return self.handle_response(response)
    
    def update_compliance_framework(self, framework_id, updates):
        """Update existing compliance framework"""
        response = self.session.put(
            f"{self.base_url}/v1/compliance/frameworks/{framework_id}",
            json=updates
        )
        return self.handle_response(response)
    
    def delete_compliance_framework(self, framework_id):
        """Delete compliance framework"""
        response = self.session.delete(
            f"{self.base_url}/v1/compliance/frameworks/{framework_id}"
        )
        return self.handle_response(response)
    
    # RevenueGrid Integration
    def create_customer_subscription(self, subscription_data):
        """Create new customer subscription"""
        response = self.session.post(
            f"{self.base_url}/v1/revenue/subscriptions",
            json=subscription_data
        )
        return self.handle_response(response)
    
    def record_usage_event(self, customer_id, usage_data):
        """Record usage event for billing"""
        response = self.session.post(
            f"{self.base_url}/v1/revenue/usage/{customer_id}",
            json=usage_data
        )
        return self.handle_response(response)
    
    # TraceGraph Integration
    def submit_privacy_request(self, request_data):
        """Submit data subject privacy request"""
        response = self.session.post(
            f"{self.base_url}/v1/privacy/requests",
            json=request_data
        )
        return self.handle_response(response)
    
    def get_data_lineage(self, data_element_id):
        """Get data lineage for specific data element"""
        response = self.session.get(
            f"{self.base_url}/v1/data/lineage/{data_element_id}"
        )
        return self.handle_response(response)
    
    # Error handling
    def handle_response(self, response):
        """Handle API response with proper error checking"""
        if response.status_code >= 200 and response.status_code < 300:
            return response.json() if response.content else None
        elif response.status_code == 401:
            raise RelayXAuthenticationError("Invalid API key or expired token")
        elif response.status_code == 403:
            raise RelayXAuthorizationError("Insufficient permissions")
        elif response.status_code == 404:
            raise RelayXNotFoundError("Resource not found")
        elif response.status_code == 429:
            raise RelayXRateLimitError("Rate limit exceeded")
        else:
            raise RelayXAPIError(f"API error: {response.status_code}", response.text)

# Custom exception classes
class RelayXAPIError(Exception):
    pass

class RelayXAuthenticationError(RelayXAPIError):
    pass

class RelayXAuthorizationError(RelayXAPIError):
    pass

class RelayXNotFoundError(RelayXAPIError):
    pass

class RelayXRateLimitError(RelayXAPIError):
    pass
```

#### 2. Pagination and Filtering

**Advanced Query Parameters**
```python
def get_contracts_with_filtering(self, filters=None, pagination=None):
    """Get contracts with advanced filtering and pagination"""
    
    params = {}
    
    # Filtering
    if filters:
        if 'status' in filters:
            params['status'] = filters['status']
        if 'created_after' in filters:
            params['created_after'] = filters['created_after']
        if 'created_before' in filters:
            params['created_before'] = filters['created_before']
        if 'contract_type' in filters:
            params['contract_type'] = filters['contract_type']
        if 'value_min' in filters:
            params['value_min'] = filters['value_min']
        if 'value_max' in filters:
            params['value_max'] = filters['value_max']
    
    # Pagination
    if pagination:
        if 'page' in pagination:
            params['page'] = pagination['page']
        if 'per_page' in pagination:
            params['per_page'] = pagination['per_page']
        if 'sort_by' in pagination:
            params['sort_by'] = pagination['sort_by']
        if 'sort_order' in pagination:
            params['sort_order'] = pagination['sort_order']
    
    response = self.session.get(
        f"{self.base_url}/v1/contracts",
        params=params
    )
    
    return self.handle_response(response)

# Usage example
client = RelayXAPIClient("your-api-key")

contracts = client.get_contracts_with_filtering(
    filters={
        'status': 'active',
        'created_after': '2024-01-01',
        'contract_type': 'software_license',
        'value_min': 10000
    },
    pagination={
        'page': 1,
        'per_page': 50,
        'sort_by': 'created_date',
        'sort_order': 'desc'
    }
)
```

## Webhook Integration

### Webhook Configuration

#### 1. Webhook Endpoint Setup

**Express.js Webhook Receiver**
```javascript
const express = require('express');
const crypto = require('crypto');
const app = express();

// Middleware for raw body parsing (needed for signature verification)
app.use('/webhooks', express.raw({ type: 'application/json' }));

// Webhook signature verification
function verifyWebhookSignature(payload, signature, secret) {
    const hmac = crypto.createHmac('sha256', secret);
    const digest = 'sha256=' + hmac.update(payload).digest('hex');
    return crypto.timingSafeEqual(Buffer.from(signature), Buffer.from(digest));
}

// Main webhook handler
app.post('/webhooks/relayx', (req, res) => {
    const signature = req.headers['x-relayx-signature'];
    const webhookSecret = process.env.RELAYX_WEBHOOK_SECRET;
    
    // Verify webhook signature
    if (!verifyWebhookSignature(req.body, signature, webhookSecret)) {
        console.error('Invalid webhook signature');
        return res.status(401).send('Invalid signature');
    }
    
    try {
        const event = JSON.parse(req.body.toString());
        
        // Route event to appropriate handler
        switch (event.type) {
            case 'compliance.framework.updated':
                handleComplianceFrameworkUpdate(event);
                break;
            
            case 'revenue.invoice.created':
                handleInvoiceCreated(event);
                break;
            
            case 'privacy.request.completed':
                handlePrivacyRequestCompleted(event);
                break;
            
            case 'contract.status.changed':
                handleContractStatusChange(event);
                break;
            
            case 'security.incident.detected':
                handleSecurityIncident(event);
                break;
            
            default:
                console.log(`Unhandled event type: ${event.type}`);
        }
        
        res.status(200).send('OK');
    } catch (error) {
        console.error('Error processing webhook:', error);
        res.status(400).send('Bad Request');
    }
});

// Event handlers
function handleComplianceFrameworkUpdate(event) {
    console.log('Compliance framework updated:', event.data);
    
    // Update internal systems
    // Send notifications
    // Trigger workflows
}

function handleInvoiceCreated(event) {
    console.log('New invoice created:', event.data);
    
    // Update accounting system
    // Send customer notification
    // Update revenue dashboards
}

function handlePrivacyRequestCompleted(event) {
    console.log('Privacy request completed:', event.data);
    
    // Notify requester
    // Update compliance records
    // Archive request data
}

function handleContractStatusChange(event) {
    console.log('Contract status changed:', event.data);
    
    // Update CRM
    // Notify stakeholders
    // Trigger approval workflows
}

function handleSecurityIncident(event) {
    console.log('Security incident detected:', event.data);
    
    // Alert security team
    // Create incident ticket
    // Trigger response procedures
}

app.listen(3000, () => {
    console.log('Webhook server listening on port 3000');
});
```

#### 2. Webhook Registration

**Managing Webhook Subscriptions**
```python
class RelayXWebhookManager:
    def __init__(self, api_client):
        self.client = api_client
    
    def create_webhook_subscription(self, webhook_config):
        """Create new webhook subscription"""
        return self.client.session.post(
            f"{self.client.base_url}/v1/webhooks",
            json=webhook_config
        )
    
    def list_webhook_subscriptions(self):
        """List all webhook subscriptions"""
        return self.client.session.get(
            f"{self.client.base_url}/v1/webhooks"
        )
    
    def update_webhook_subscription(self, webhook_id, updates):
        """Update existing webhook subscription"""
        return self.client.session.put(
            f"{self.client.base_url}/v1/webhooks/{webhook_id}",
            json=updates
        )
    
    def delete_webhook_subscription(self, webhook_id):
        """Delete webhook subscription"""
        return self.client.session.delete(
            f"{self.client.base_url}/v1/webhooks/{webhook_id}"
        )
    
    def test_webhook_endpoint(self, webhook_id):
        """Send test event to webhook endpoint"""
        return self.client.session.post(
            f"{self.client.base_url}/v1/webhooks/{webhook_id}/test"
        )

# Usage example
webhook_manager = RelayXWebhookManager(api_client)

# Create webhook for compliance events
compliance_webhook = webhook_manager.create_webhook_subscription({
    "url": "https://your-app.com/webhooks/relayx",
    "events": [
        "compliance.framework.created",
        "compliance.framework.updated", 
        "compliance.assessment.completed",
        "compliance.violation.detected"
    ],
    "secret": "your-webhook-secret",
    "active": True,
    "description": "Compliance events integration"
})

# Create webhook for revenue events
revenue_webhook = webhook_manager.create_webhook_subscription({
    "url": "https://your-app.com/webhooks/relayx",
    "events": [
        "revenue.subscription.created",
        "revenue.invoice.generated",
        "revenue.payment.received",
        "revenue.usage.threshold.exceeded"
    ],
    "secret": "your-webhook-secret",
    "active": True,
    "description": "Revenue events integration"
})
```

## GraphQL Integration

### GraphQL Client Implementation

**Advanced GraphQL Operations**
```javascript
const { GraphQLClient } = require('graphql-request');

class RelayXGraphQLClient {
    constructor(apiKey, endpoint = 'https://api.relayx.com/graphql') {
        this.client = new GraphQLClient(endpoint, {
            headers: {
                'X-API-Key': apiKey,
                'Content-Type': 'application/json'
            }
        });
    }
    
    // Complex compliance data query
    async getComplianceOverview(tenantId, frameworkIds) {
        const query = `
            query GetComplianceOverview($tenantId: ID!, $frameworkIds: [ID!]!) {
                tenant(id: $tenantId) {
                    id
                    name
                    complianceFrameworks(ids: $frameworkIds) {
                        edges {
                            node {
                                id
                                name
                                version
                                overallScore
                                controls {
                                    edges {
                                        node {
                                            id
                                            name
                                            status
                                            riskLevel
                                            lastAssessed
                                            evidence {
                                                edges {
                                                    node {
                                                        id
                                                        type
                                                        quality
                                                        collectedAt
                                                    }
                                                }
                                            }
                                        }
                                    }
                                }
                                assessments(last: 5) {
                                    edges {
                                        node {
                                            id
                                            status
                                            score
                                            startedAt
                                            completedAt
                                            findings {
                                                total
                                                critical
                                                high
                                                medium
                                                low
                                            }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        `;
        
        const variables = { tenantId, frameworkIds };
        return await this.client.request(query, variables);
    }
    
    // Revenue analytics query
    async getRevenueAnalytics(customerId, startDate, endDate) {
        const query = `
            query GetRevenueAnalytics($customerId: ID!, $startDate: DateTime!, $endDate: DateTime!) {
                customer(id: $customerId) {
                    id
                    name
                    subscriptions {
                        edges {
                            node {
                                id
                                plan {
                                    name
                                    pricing {
                                        baseAmount
                                        currency
                                    }
                                }
                                status
                                currentPeriodStart
                                currentPeriodEnd
                                usage(startDate: $startDate, endDate: $endDate) {
                                    totalUsage
                                    billedAmount
                                    meters {
                                        name
                                        value
                                        unit
                                    }
                                }
                            }
                        }
                    }
                    invoices(startDate: $startDate, endDate: $endDate) {
                        edges {
                            node {
                                id
                                number
                                amount
                                status
                                dueDate
                                paidAt
                                lineItems {
                                    description
                                    amount
                                    quantity
                                }
                            }
                        }
                    }
                    metrics {
                        lifetimeValue
                        monthlyRecurringRevenue
                        churnRisk
                    }
                }
            }
        `;
        
        const variables = { customerId, startDate, endDate };
        return await this.client.request(query, variables);
    }
    
    // Data lineage query
    async getDataLineage(dataElementId, depth = 3) {
        const query = `
            query GetDataLineage($dataElementId: ID!, $depth: Int!) {
                dataElement(id: $dataElementId) {
                    id
                    name
                    type
                    classification
                    location {
                        system
                        database
                        table
                        field
                    }
                    upstreamDependencies(depth: $depth) {
                        edges {
                            node {
                                id
                                name
                                type
                                transformations {
                                    type
                                    description
                                }
                                source {
                                    system
                                    location
                                }
                            }
                        }
                    }
                    downstreamConsumers(depth: $depth) {
                        edges {
                            node {
                                id
                                name
                                type
                                purpose
                                consumer {
                                    system
                                    application
                                }
                            }
                        }
                    }
                    privacyImpact {
                        personalDataTypes
                        lawfulBasis
                        retentionPeriod
                        dataSubjectRights
                    }
                }
            }
        `;
        
        const variables = { dataElementId, depth };
        return await this.client.request(query, variables);
    }
    
    // Contract management mutation
    async createContract(contractData) {
        const mutation = `
            mutation CreateContract($input: CreateContractInput!) {
                createContract(input: $input) {
                    contract {
                        id
                        title
                        status
                        parties {
                            name
                            role
                            contact
                        }
                        terms {
                            effectiveDate
                            expirationDate
                            renewalTerms
                            paymentTerms
                        }
                        riskAssessment {
                            overallScore
                            riskFactors {
                                category
                                severity
                                description
                            }
                        }
                    }
                    errors {
                        field
                        message
                    }
                }
            }
        `;
        
        const variables = { input: contractData };
        return await this.client.request(mutation, variables);
    }
}

// Usage examples
const client = new RelayXGraphQLClient('your-api-key');

// Get comprehensive compliance overview
const complianceData = await client.getComplianceOverview(
    'tenant_123',
    ['framework_soc2', 'framework_gdpr']
);

// Get detailed revenue analytics
const revenueData = await client.getRevenueAnalytics(
    'customer_456',
    '2024-01-01T00:00:00Z',
    '2024-12-31T23:59:59Z'
);

// Trace data lineage
const lineageData = await client.getDataLineage('data_element_789', 5);
```

## Batch Processing Integration

### ETL Pipeline Integration

**Data Import/Export Operations**
```python
import pandas as pd
import json
from datetime import datetime, timedelta

class RelayXBatchProcessor:
    def __init__(self, api_client):
        self.client = api_client
    
    def bulk_import_compliance_data(self, csv_file_path):
        """Bulk import compliance data from CSV"""
        
        # Read CSV data
        df = pd.read_csv(csv_file_path)
        
        # Validate data structure
        required_columns = ['framework_id', 'control_id', 'status', 'evidence_url']
        if not all(col in df.columns for col in required_columns):
            raise ValueError(f"CSV must contain columns: {required_columns}")
        
        # Process in batches
        batch_size = 100
        results = []
        
        for i in range(0, len(df), batch_size):
            batch = df.iloc[i:i+batch_size]
            
            # Convert to API format
            batch_data = []
            for _, row in batch.iterrows():
                batch_data.append({
                    'framework_id': row['framework_id'],
                    'control_id': row['control_id'],
                    'status': row['status'],
                    'evidence': {
                        'url': row['evidence_url'],
                        'collected_at': datetime.utcnow().isoformat()
                    },
                    'metadata': {
                        'import_source': 'batch_upload',
                        'import_timestamp': datetime.utcnow().isoformat()
                    }
                })
            
            # Submit batch
            response = self.client.session.post(
                f"{self.client.base_url}/v1/compliance/evidence/batch",
                json={'evidence_records': batch_data}
            )
            
            results.append(self.client.handle_response(response))
            
            # Progress logging
            print(f"Processed batch {i//batch_size + 1}, records {i+1}-{min(i+batch_size, len(df))}")
        
        return results
    
    def export_revenue_data(self, start_date, end_date, format='csv'):
        """Export revenue data for specified period"""
        
        # Get revenue data
        response = self.client.session.get(
            f"{self.client.base_url}/v1/revenue/export",
            params={
                'start_date': start_date,
                'end_date': end_date,
                'format': format,
                'include_usage': True,
                'include_invoices': True,
                'include_payments': True
            }
        )
        
        if format == 'csv':
            # Save CSV file
            filename = f"revenue_export_{start_date}_{end_date}.csv"
            with open(filename, 'wb') as f:
                f.write(response.content)
            return filename
        else:
            return response.json()
    
    def sync_customer_data(self, crm_connection_string):
        """Sync customer data from CRM system"""
        
        # This is a conceptual example - actual implementation
        # would depend on your CRM system's API
        
        # Get updated customers from CRM
        crm_customers = self.fetch_crm_customers(crm_connection_string)
        
        # Get existing customers from RelayX
        existing_customers = self.client.session.get(
            f"{self.client.base_url}/v1/revenue/customers"
        ).json()
        
        existing_customer_ids = {
            customer['external_id']: customer['id'] 
            for customer in existing_customers['data']
        }
        
        # Process updates and creates
        for crm_customer in crm_customers:
            customer_data = {
                'external_id': crm_customer['id'],
                'name': crm_customer['name'],
                'email': crm_customer['email'],
                'industry': crm_customer['industry'],
                'size': crm_customer['employee_count'],
                'metadata': {
                    'crm_id': crm_customer['id'],
                    'last_sync': datetime.utcnow().isoformat()
                }
            }
            
            if crm_customer['id'] in existing_customer_ids:
                # Update existing customer
                customer_id = existing_customer_ids[crm_customer['id']]
                self.client.session.put(
                    f"{self.client.base_url}/v1/revenue/customers/{customer_id}",
                    json=customer_data
                )
            else:
                # Create new customer
                self.client.session.post(
                    f"{self.client.base_url}/v1/revenue/customers",
                    json=customer_data
                )
    
    def fetch_crm_customers(self, connection_string):
        """Fetch customers from CRM system"""
        # Implementation depends on CRM system
        # This is a placeholder
        pass
```

## Real-Time Streaming Integration

### Message Queue Integration

**Apache Kafka Integration**
```python
from kafka import KafkaProducer, KafkaConsumer
import json
import logging

class RelayXKafkaIntegration:
    def __init__(self, api_client, kafka_config):
        self.client = api_client
        self.kafka_config = kafka_config
        self.producer = KafkaProducer(
            **kafka_config,
            value_serializer=lambda x: json.dumps(x).encode('utf-8')
        )
        
    def stream_usage_events(self, topic='relayx-usage-events'):
        """Stream usage events to RelayX RevenueGrid"""
        
        consumer = KafkaConsumer(
            topic,
            **self.kafka_config,
            value_deserializer=lambda x: json.loads(x.decode('utf-8'))
        )
        
        for message in consumer:
            try:
                usage_event = message.value
                
                # Transform to RelayX format
                relayx_event = {
                    'customer_id': usage_event['customer_id'],
                    'event_timestamp': usage_event['timestamp'],
                    'meter_name': usage_event['feature'],
                    'value': usage_event['quantity'],
                    'dimensions': {
                        'region': usage_event.get('region', 'unknown'),
                        'plan_tier': usage_event.get('plan_tier', 'standard'),
                        'api_version': usage_event.get('api_version', 'v1')
                    },
                    'metadata': {
                        'source': 'kafka_stream',
                        'original_event_id': usage_event.get('event_id')
                    }
                }
                
                # Send to RelayX
                response = self.client.session.post(
                    f"{self.client.base_url}/v1/revenue/usage-events",
                    json=relayx_event
                )
                
                if response.status_code != 201:
                    logging.error(f"Failed to send usage event: {response.text}")
                
            except Exception as e:
                logging.error(f"Error processing usage event: {e}")
    
    def stream_security_events(self, topic='security-events'):
        """Stream security events to TrustMesh"""
        
        consumer = KafkaConsumer(
            topic,
            **self.kafka_config,
            value_deserializer=lambda x: json.loads(x.decode('utf-8'))
        )
        
        for message in consumer:
            try:
                security_event = message.value
                
                # Transform to TrustMesh format
                trustmesh_event = {
                    'event_type': security_event['event_type'],
                    'timestamp': security_event['timestamp'],
                    'source_ip': security_event['source_ip'],
                    'user_id': security_event.get('user_id'),
                    'device_id': security_event.get('device_id'),
                    'severity': security_event.get('severity', 'medium'),
                    'details': security_event.get('details', {}),
                    'metadata': {
                        'source_system': security_event.get('source_system'),
                        'correlation_id': security_event.get('correlation_id')
                    }
                }
                
                # Send to TrustMesh
                response = self.client.session.post(
                    f"{self.client.base_url}/v1/security/events",
                    json=trustmesh_event
                )
                
                if response.status_code not in [200, 201]:
                    logging.error(f"Failed to send security event: {response.text}")
                
            except Exception as e:
                logging.error(f"Error processing security event: {e}")

# Usage
kafka_config = {
    'bootstrap_servers': ['localhost:9092'],
    'group_id': 'relayx-integration',
    'auto_offset_reset': 'latest'
}

kafka_integration = RelayXKafkaIntegration(api_client, kafka_config)

# Start streaming in separate threads
import threading

usage_thread = threading.Thread(target=kafka_integration.stream_usage_events)
security_thread = threading.Thread(target=kafka_integration.stream_security_events)

usage_thread.start()
security_thread.start()
```

## Error Handling & Resilience

### Comprehensive Error Handling

**Retry Logic and Circuit Breaker**
```python
import time
import random
from functools import wraps
from enum import Enum

class CircuitBreakerState(Enum):
    CLOSED = "closed"
    OPEN = "open"
    HALF_OPEN = "half_open"

class CircuitBreaker:
    def __init__(self, failure_threshold=5, timeout=60):
        self.failure_threshold = failure_threshold
        self.timeout = timeout
        self.failure_count = 0
        self.last_failure_time = None
        self.state = CircuitBreakerState.CLOSED
    
    def call(self, func, *args, **kwargs):
        if self.state == CircuitBreakerState.OPEN:
            if time.time() - self.last_failure_time > self.timeout:
                self.state = CircuitBreakerState.HALF_OPEN
            else:
                raise Exception("Circuit breaker is OPEN")
        
        try:
            result = func(*args, **kwargs)
            self.on_success()
            return result
        except Exception as e:
            self.on_failure()
            raise e
    
    def on_success(self):
        self.failure_count = 0
        self.state = CircuitBreakerState.CLOSED
    
    def on_failure(self):
        self.failure_count += 1
        self.last_failure_time = time.time()
        
        if self.failure_count >= self.failure_threshold:
            self.state = CircuitBreakerState.OPEN

def retry_with_backoff(max_retries=3, base_delay=1, max_delay=60, backoff_factor=2):
    """Decorator for retry logic with exponential backoff"""
    def decorator(func):
        @wraps(func)
        def wrapper(*args, **kwargs):
            last_exception = None
            
            for attempt in range(max_retries + 1):
                try:
                    return func(*args, **kwargs)
                except (requests.exceptions.RequestException, 
                        RelayXRateLimitError, 
                        RelayXAPIError) as e:
                    last_exception = e
                    
                    if attempt == max_retries:
                        break
                    
                    # Calculate delay with jitter
                    delay = min(
                        base_delay * (backoff_factor ** attempt) + random.uniform(0, 1),
                        max_delay
                    )
                    
                    print(f"Attempt {attempt + 1} failed: {e}. Retrying in {delay:.2f}s")
                    time.sleep(delay)
            
            raise last_exception
        return wrapper
    return decorator

class ResilientRelayXClient:
    def __init__(self, api_key, base_url="https://api.relayx.com"):
        self.api_key = api_key
        self.base_url = base_url
        self.session = requests.Session()
        self.session.headers.update({
            'X-API-Key': api_key,
            'Content-Type': 'application/json'
        })
        
        # Circuit breakers for different service endpoints
        self.circuit_breakers = {
            'compliance': CircuitBreaker(failure_threshold=3, timeout=30),
            'revenue': CircuitBreaker(failure_threshold=3, timeout=30),
            'privacy': CircuitBreaker(failure_threshold=3, timeout=30),
            'contracts': CircuitBreaker(failure_threshold=3, timeout=30),
            'security': CircuitBreaker(failure_threshold=3, timeout=30)
        }
    
    @retry_with_backoff(max_retries=3, base_delay=1, max_delay=30)
    def make_api_call(self, method, endpoint, service_type, **kwargs):
        """Make resilient API call with circuit breaker and retry logic"""
        
        circuit_breaker = self.circuit_breakers.get(service_type, self.circuit_breakers['compliance'])
        
        def api_call():
            response = self.session.request(method, f"{self.base_url}{endpoint}", **kwargs)
            
            # Handle rate limiting
            if response.status_code == 429:
                retry_after = int(response.headers.get('Retry-After', 60))
                raise RelayXRateLimitError(f"Rate limited. Retry after {retry_after}s")
            
            # Handle other errors
            if response.status_code >= 400:
                raise RelayXAPIError(f"API error: {response.status_code}", response.text)
            
            return response
        
        return circuit_breaker.call(api_call)
    
    def get_compliance_frameworks_resilient(self):
        """Get compliance frameworks with full resilience"""
        try:
            response = self.make_api_call(
                'GET', 
                '/v1/compliance/frameworks', 
                'compliance'
            )
            return response.json()
        except Exception as e:
            # Fallback to cached data or default response
            return self.get_cached_frameworks_or_default()
    
    def get_cached_frameworks_or_default(self):
        """Fallback method for when API is unavailable"""
        # Implement caching logic here
        return {
            'data': [],
            'message': 'Service temporarily unavailable, showing cached data',
            'cached': True
        }
```

## Integration Testing

### Comprehensive Test Suite

**Integration Test Framework**
```python
import unittest
import responses
import json
from unittest.mock import patch, MagicMock

class TestRelayXIntegration(unittest.TestCase):
    def setUp(self):
        self.api_key = "test_api_key_123"
        self.base_url = "https://api.relayx.com"
        self.client = RelayXAPIClient(self.api_key, self.base_url)
    
    @responses.activate
    def test_create_compliance_framework(self):
        """Test compliance framework creation"""
        
        # Mock API response
        responses.add(
            responses.POST,
            f"{self.base_url}/v1/compliance/frameworks",
            json={
                "id": "framework_123",
                "name": "SOC 2 Type II",
                "version": "2017",
                "status": "active"
            },
            status=201
        )
        
        framework_data = {
            "name": "SOC 2 Type II",
            "version": "2017",
            "description": "SOC 2 Type II compliance framework"
        }
        
        result = self.client.create_compliance_framework(framework_data)
        
        self.assertEqual(result['id'], 'framework_123')
        self.assertEqual(result['name'], 'SOC 2 Type II')
        self.assertEqual(len(responses.calls), 1)
        self.assertEqual(responses.calls[0].request.url, f"{self.base_url}/v1/compliance/frameworks")
    
    @responses.activate
    def test_api_error_handling(self):
        """Test API error handling"""
        
        # Mock API error response
        responses.add(
            responses.GET,
            f"{self.base_url}/v1/compliance/frameworks/nonexistent",
            json={"error": "Framework not found"},
            status=404
        )
        
        with self.assertRaises(RelayXNotFoundError):
            self.client.get_compliance_framework("nonexistent")
    
    @responses.activate
    def test_rate_limiting_handling(self):
        """Test rate limiting handling"""
        
        # Mock rate limit response
        responses.add(
            responses.GET,
            f"{self.base_url}/v1/compliance/frameworks",
            json={"error": "Rate limit exceeded"},
            status=429,
            headers={"Retry-After": "60"}
        )
        
        with self.assertRaises(RelayXRateLimitError):
            self.client.session.get(f"{self.base_url}/v1/compliance/frameworks")
    
    def test_webhook_signature_verification(self):
        """Test webhook signature verification"""
        
        payload = '{"type":"compliance.framework.updated","data":{"id":"123"}}'
        secret = "webhook_secret_123"
        
        # Generate valid signature
        import hmac
        import hashlib
        signature = 'sha256=' + hmac.new(
            secret.encode('utf-8'),
            payload.encode('utf-8'),
            hashlib.sha256
        ).hexdigest()
        
        # Test valid signature
        self.assertTrue(verifyWebhookSignature(payload, signature, secret))
        
        # Test invalid signature
        invalid_signature = 'sha256=invalid_signature'
        self.assertFalse(verifyWebhookSignature(payload, invalid_signature, secret))
    
    @patch('kafka.KafkaProducer')
    def test_kafka_integration(self, mock_producer):
        """Test Kafka integration"""
        
        mock_producer_instance = MagicMock()
        mock_producer.return_value = mock_producer_instance
        
        kafka_config = {'bootstrap_servers': ['localhost:9092']}
        kafka_integration = RelayXKafkaIntegration(self.client, kafka_config)
        
        # Test event production
        event_data = {
            'customer_id': 'customer_123',
            'timestamp': '2024-10-18T14:30:00Z',
            'feature': 'api_calls',
            'quantity': 100
        }
        
        kafka_integration.producer.send('test-topic', event_data)
        
        # Verify producer was called
        mock_producer_instance.send.assert_called_once_with('test-topic', event_data)

if __name__ == '__main__':
    unittest.main()
```

## Performance Optimization

### Caching Strategies

**Multi-Level Caching Implementation**
```python
import redis
import pickle
import hashlib
from functools import wraps
from datetime import datetime, timedelta

class RelayXCacheManager:
    def __init__(self, redis_url="redis://localhost:6379"):
        self.redis_client = redis.from_url(redis_url)
        self.memory_cache = {}
        self.cache_stats = {
            'hits': 0,
            'misses': 0,
            'redis_hits': 0,
            'memory_hits': 0
        }
    
    def cache_key(self, *args, **kwargs):
        """Generate cache key from arguments"""
        key_data = str(args) + str(sorted(kwargs.items()))
        return hashlib.md5(key_data.encode()).hexdigest()
    
    def cache_api_response(self, ttl=300, use_memory=True, use_redis=True):
        """Decorator for caching API responses"""
        def decorator(func):
            @wraps(func)
            def wrapper(*args, **kwargs):
                cache_key = self.cache_key(*args, **kwargs)
                
                # Try memory cache first
                if use_memory and cache_key in self.memory_cache:
                    cached_data, expiry = self.memory_cache[cache_key]
                    if datetime.now() < expiry:
                        self.cache_stats['hits'] += 1
                        self.cache_stats['memory_hits'] += 1
                        return cached_data
                    else:
                        del self.memory_cache[cache_key]
                
                # Try Redis cache
                if use_redis:
                    try:
                        cached_data = self.redis_client.get(f"relayx:cache:{cache_key}")
                        if cached_data:
                            result = pickle.loads(cached_data)
                            self.cache_stats['hits'] += 1
                            self.cache_stats['redis_hits'] += 1
                            
                            # Store in memory cache for faster access
                            if use_memory:
                                self.memory_cache[cache_key] = (
                                    result, 
                                    datetime.now() + timedelta(seconds=min(ttl, 60))
                                )
                            
                            return result
                    except Exception as e:
                        print(f"Redis cache error: {e}")
                
                # Cache miss - call function
                self.cache_stats['misses'] += 1
                result = func(*args, **kwargs)
                
                # Store in caches
                if use_redis:
                    try:
                        self.redis_client.setex(
                            f"relayx:cache:{cache_key}",
                            ttl,
                            pickle.dumps(result)
                        )
                    except Exception as e:
                        print(f"Redis cache store error: {e}")
                
                if use_memory:
                    self.memory_cache[cache_key] = (
                        result,
                        datetime.now() + timedelta(seconds=min(ttl, 300))
                    )
                
                return result
            return wrapper
        return decorator
    
    def invalidate_cache_pattern(self, pattern):
        """Invalidate cache entries matching pattern"""
        try:
            keys = self.redis_client.keys(f"relayx:cache:*{pattern}*")
            if keys:
                self.redis_client.delete(*keys)
        except Exception as e:
            print(f"Cache invalidation error: {e}")
    
    def get_cache_stats(self):
        """Get cache performance statistics"""
        total_requests = self.cache_stats['hits'] + self.cache_stats['misses']
        hit_rate = (self.cache_stats['hits'] / total_requests * 100) if total_requests > 0 else 0
        
        return {
            'hit_rate': f"{hit_rate:.2f}%",
            'total_requests': total_requests,
            'cache_hits': self.cache_stats['hits'],
            'cache_misses': self.cache_stats['misses'],
            'memory_hits': self.cache_stats['memory_hits'],
            'redis_hits': self.cache_stats['redis_hits']
        }

# Enhanced API client with caching
class CachedRelayXClient(RelayXAPIClient):
    def __init__(self, api_key, base_url="https://api.relayx.com"):
        super().__init__(api_key, base_url)
        self.cache_manager = RelayXCacheManager()
    
    @cache_manager.cache_api_response(ttl=600)  # 10 minutes
    def get_compliance_frameworks_cached(self):
        """Get compliance frameworks with caching"""
        return super().get_compliance_frameworks()
    
    @cache_manager.cache_api_response(ttl=300)  # 5 minutes
    def get_customer_subscription_cached(self, customer_id):
        """Get customer subscription with caching"""
        return super().get_customer_subscription(customer_id)
    
    def invalidate_customer_cache(self, customer_id):
        """Invalidate all cache entries for a customer"""
        self.cache_manager.invalidate_cache_pattern(f"customer_{customer_id}")
```

This comprehensive integration guide provides everything needed to successfully integrate with the RelayX platform. From basic API calls to advanced streaming integrations, error handling, and performance optimization, developers have all the tools and examples necessary to build robust, scalable integrations with RelayX services.

<function_calls>
<invoke name="TodoWrite">
<parameter name="todos">[{"content": "Create docs directory structure", "status": "completed", "id": "1"}, {"content": "Create terminology and glossary documentation", "status": "completed", "id": "2"}, {"content": "Document platform overview and architecture", "status": "completed", "id": "3"}, {"content": "Create ComplianceHub feature documentation", "status": "completed", "id": "4"}, {"content": "Create RevenueGrid feature documentation", "status": "completed", "id": "5"}, {"content": "Create TraceGraph feature documentation", "status": "completed", "id": "6"}, {"content": "Create ContractGuard feature documentation", "status": "completed", "id": "7"}, {"content": "Create TrustMesh feature documentation", "status": "completed", "id": "8"}, {"content": "Create integration guides and examples", "status": "completed", "id": "9"}, {"content": "Create API theory and design principles", "status": "in_progress", "id": "10"}]