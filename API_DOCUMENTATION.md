# RelayX Backend API Documentation

This document provides comprehensive API documentation for all RelayX backend services.

## Overview

RelayX consists of multiple specialized microservices:

- **ComplianceHub** - Compliance framework management, controls, policies, and audit packs
- **RevenueGrid** - Usage metering, pricing, invoicing, and payments
- **TraceGraph** - Data lineage tracking, identity management, and erasure campaigns
- **ContractGuard** - Schema management, validation, and canary rollouts
- **TrustMesh** - Data residency, BYOK (Bring Your Own Key), and audit trails

## Authentication

### HMAC Authentication
Most APIs use HMAC-SHA256 authentication with the following headers:
```
Authorization: Bearer <token>
X-Timestamp: <unix_timestamp>
X-Signature: <hmac_signature>
```

### Bearer Token Authentication
Some endpoints use simple Bearer token authentication:
```
Authorization: Bearer <api_token>
X-Tenant-ID: <tenant_identifier>
```

---

## ComplianceHub API (comp-api)

ComplianceHub manages compliance frameworks, controls, policies, and audit packs.

**Base URL**: `/v1/compliance`

### Health & Status

#### GET /health
Health check endpoint.

**Response**:
```json
{
  "status": "ok",
  "service": "comp-api",
  "timestamp": 1640995200
}
```

#### GET /ready
Readiness check including database connectivity.

**Response**:
```json
{
  "status": "ready"
}
```

### Frameworks

#### GET /v1/compliance/frameworks
Retrieve compliance frameworks with coverage information.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Response**:
```json
[
  {
    "key": "soc2",
    "name": "SOC 2 Type II",
    "coverage_pct": 85.5
  }
]
```

### Controls

#### GET /v1/compliance/controls
Retrieve compliance controls.

**Query Parameters**:
- `framework` (string, optional): Filter by framework key
- `tenant_id` (string, optional): Tenant identifier

**Response**:
```json
[
  {
    "key": "access_control",
    "name": "Access Control Management",
    "framework": "soc2",
    "status": "passing",
    "last_run": "2024-01-01T00:00:00Z"
  }
]
```

#### POST /v1/compliance/controls/{key}/run
Execute a specific compliance control.

**Path Parameters**:
- `key` (string): Control identifier

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Response**:
```json
{
  "status": "passing",
  "evidence_ids": ["evi_123", "evi_456"],
  "message": "Control executed successfully",
  "run_at": "2024-01-01T00:00:00Z"
}
```

### Status & Violations

#### GET /v1/compliance/status/summary
Get compliance status summary for a tenant.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Response**:
```json
{
  "total_controls": 50,
  "passing": 42,
  "failing": 6,
  "not_run": 2,
  "coverage_pct": 84.0
}
```

#### GET /v1/compliance/violations
Retrieve compliance violations.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier
- `status` (string, optional): Filter by violation status

**Response**:
```json
[
  {
    "id": "vio_123",
    "control_key": "access_control",
    "severity": "high",
    "status": "open",
    "message": "Insufficient access controls detected",
    "detected_at": "2024-01-01T00:00:00Z"
  }
]
```

### Policies

#### GET /v1/compliance/policies
Retrieve compliance policies.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier
- `active` (boolean, optional): Filter by active status

**Response**:
```json
[
  {
    "id": "pol_123",
    "tenant_id": "tenant_456",
    "json": { "rules": [...] },
    "active": true,
    "created_at": "2024-01-01T00:00:00Z"
  }
]
```

#### PUT /v1/compliance/policies/{id}
Update a compliance policy.

**Path Parameters**:
- `id` (string): Policy identifier

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Request Body**:
```json
{
  "json": { "rules": [...] },
  "active": true
}
```

**Response**:
```json
{
  "status": "updated"
}
```

#### POST /v1/compliance/preflight
Evaluate policies before deployment.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Request Body**:
```json
{
  "policy_id": "pol_123",
  "context": { "environment": "production" }
}
```

**Response**:
```json
{
  "allowed": true,
  "violations": [],
  "warnings": ["Policy may impact performance"]
}
```

### Evidence

#### POST /v1/compliance/evidence/collect
Initiate evidence collection.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Request Body**:
```json
{
  "control_key": "access_control",
  "evidence_type": "logs"
}
```

**Response**:
```json
{
  "error": "evidence collection not implemented"
}
```

#### GET /v1/compliance/evidence/{id}
Retrieve evidence with signed URL.

**Path Parameters**:
- `id` (string): Evidence identifier

**Response**:
```json
{
  "signed_url": "https://storage.example.com/evidence/123?signature=...",
  "meta": { "size": 1024, "type": "application/json" },
  "hash": "sha256:abc123...",
  "expires_at": "2024-01-01T01:00:00Z"
}
```

### Audit Packs

#### POST /v1/compliance/audit-packs
Generate an audit pack.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Request Body**:
```json
{
  "framework": "soc2",
  "since": "2024-01-01T00:00:00Z",
  "until": "2024-03-31T23:59:59Z"
}
```

**Response**:
```json
{
  "pack_id": "pack_123",
  "url_pdf": "https://storage.example.com/packs/123.pdf",
  "url_zip": "https://storage.example.com/packs/123.zip",
  "hash": "sha256:def456...",
  "anchored": true,
  "anchor_ref": "blockchain_tx_789"
}
```

#### GET /v1/compliance/audit-packs/{id}
Retrieve audit pack information.

**Path Parameters**:
- `id` (string): Audit pack identifier

**Response**:
```json
{
  "id": "pack_123",
  "tenant_id": "tenant_456",
  "framework": "soc2",
  "status": "completed",
  "url_pdf": "https://storage.example.com/packs/123.pdf",
  "created_at": "2024-01-01T00:00:00Z"
}
```

### Auditor Sessions

#### POST /v1/compliance/auditors/sessions
Create temporary auditor access session.

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Request Body**:
```json
{
  "scope": ["frameworks", "controls", "evidence"],
  "expires_at": "2024-01-01T12:00:00Z"
}
```

**Response**:
```json
{
  "session_id": "cs_123456789",
  "magic_link": "https://api.example.com/v1/compliance/audit?token=...",
  "expires_at": "2024-01-01T12:00:00Z"
}
```

#### DELETE /v1/compliance/auditors/sessions/{id}
Revoke auditor session.

**Path Parameters**:
- `id` (string): Session identifier

**Query Parameters**:
- `tenant_id` (string): Tenant identifier

**Response**:
```json
{
  "status": "deleted"
}
```

---

## RevenueGrid API (rev-api)

RevenueGrid handles usage metering, pricing, invoicing, and payments.

**Base URL**: `/v1`

### Health

#### GET /health
Health check endpoint.

**Response**:
```json
{
  "status": "ok",
  "service": "rev-api",
  "timestamp": 1640995200
}
```

### Runtime Operations

#### POST /v1/runtime/meter
Submit usage events for metering.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "tenant_id": "tenant_123",
  "feature_id": "api_calls",
  "metric_id": "requests",
  "value": 100,
  "timestamp": "2024-01-01T00:00:00Z",
  "metadata": { "endpoint": "/api/users" }
}
```

**Response**:
```json
{
  "status": "accepted"
}
```

#### GET /v1/runtime/usage
Retrieve usage data.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Query Parameters**:
- `feature_id` (string, optional): Filter by feature UUID
- `metric_id` (string, optional): Filter by metric UUID

**Response**:
```json
{
  "tenant_id": "tenant_123",
  "usage": [
    {
      "feature_id": "api_calls",
      "metric_id": "requests",
      "value": 5000,
      "period_start": "2024-01-01T00:00:00Z",
      "period_end": "2024-01-31T23:59:59Z"
    }
  ]
}
```

#### POST /v1/runtime/entitlements/check
Check entitlement for usage.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "tenant_id": "tenant_123",
  "feature_id": "api_calls",
  "requested_usage": 100
}
```

**Response**:
```json
{
  "allowed": true,
  "remaining": 4900,
  "limit": 10000,
  "reset_at": "2024-02-01T00:00:00Z"
}
```

#### POST /v1/runtime/quotes
Generate pricing quote.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "tenant_id": "tenant_123",
  "features": [
    {
      "feature_id": "api_calls",
      "quantity": 10000
    }
  ]
}
```

**Response**:
```json
{
  "quote_id": "quote_123",
  "total": 99.99,
  "currency": "USD",
  "line_items": [
    {
      "feature_id": "api_calls",
      "quantity": 10000,
      "unit_price": 0.01,
      "total": 99.99
    }
  ]
}
```

### Admin Operations

#### POST /v1/admin/invoices
Generate invoice for customer.

**Headers**:
```
Authorization: Bearer <admin_token>
```

**Request Body**:
```json
{
  "customer_id": "cust_123"
}
```

**Response**:
```json
{
  "id": "inv_123",
  "customer_id": "cust_123",
  "invoice_number": "INV-2024-001",
  "status": "draft",
  "total": 99.99,
  "currency": "USD",
  "due_date": "2024-02-01T00:00:00Z"
}
```

#### GET /v1/admin/invoices/{id}
Retrieve invoice details.

**Path Parameters**:
- `id` (string): Invoice UUID

**Headers**:
```
Authorization: Bearer <admin_token>
```

**Response**:
```json
{
  "id": "inv_123",
  "customer_id": "cust_123",
  "invoice_number": "INV-2024-001",
  "status": "finalized",
  "currency": "USD",
  "subtotal": 99.99,
  "tax_amount": 8.00,
  "total": 107.99,
  "amount_due": 107.99,
  "line_items": [
    {
      "description": "API Usage - January 2024",
      "quantity": 10000,
      "unit_price": 0.01,
      "total": 99.99
    }
  ],
  "created_at": "2024-01-01T00:00:00Z"
}
```

#### POST /v1/admin/invoices/{id}/finalize
Finalize invoice for payment.

**Path Parameters**:
- `id` (string): Invoice UUID

**Headers**:
```
Authorization: Bearer <admin_token>
```

**Response**:
```json
{
  "status": "finalized"
}
```

#### POST /v1/admin/payments
Create payment for invoice.

**Headers**:
```
Authorization: Bearer <admin_token>
```

**Request Body**:
```json
{
  "invoice_id": "inv_123",
  "gateway": "stripe"
}
```

**Response**:
```json
{
  "payment_id": "pay_123",
  "status": "pending",
  "amount": 107.99,
  "currency": "USD",
  "gateway": "stripe",
  "gateway_payment_id": "pi_stripe123"
}
```

#### POST /v1/admin/webhooks/{gateway}
Handle payment gateway webhooks.

**Path Parameters**:
- `gateway` (string): Payment gateway (stripe|razorpay)

**Headers**:
```
Stripe-Signature: <signature> (for Stripe)
X-Razorpay-Signature: <signature> (for Razorpay)
```

**Response**:
```json
{
  "status": "processed"
}
```

---

## TraceGraph API (trace-api)

TraceGraph manages data lineage tracking, identity management, and data erasure campaigns.

**Base URL**: `/v1/trace`

### Identity Lineage

#### POST /v1/trace/lookup
Query identity lineage across vendors.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "identity": {
    "kind": "email",
    "value": "user@example.com"
  },
  "since": "2024-01-01T00:00:00Z",
  "until": "2024-01-31T23:59:59Z"
}
```

**Response**:
```json
{
  "vendors": [
    {
      "vendor_id": "salesforce",
      "name": "Salesforce CRM",
      "count": 15,
      "first_seen": "2024-01-05T10:30:00Z",
      "last_seen": "2024-01-28T16:45:00Z",
      "paths": ["/contacts", "/leads"]
    }
  ]
}
```

#### POST /v1/trace/field-map
Query field usage across vendors and subscriptions.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "path": "user.email",
  "since": "2024-01-01T00:00:00Z",
  "until": "2024-01-31T23:59:59Z"
}
```

**Response**:
```json
{
  "vendors": [
    {
      "vendor_id": "salesforce",
      "count": 1250
    }
  ],
  "subscriptions": [
    {
      "subscription_id": "sub_123",
      "count": 450
    }
  ]
}
```

### Erasure Campaigns

#### POST /v1/trace/erasure-campaigns
Create data erasure campaign.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "identity": {
    "kind": "email",
    "value": "user@example.com"
  },
  "dry_run": false,
  "since": "2024-01-01T00:00:00Z",
  "until": "2024-01-31T23:59:59Z"
}
```

**Response**:
```json
{
  "campaign_id": "camp_123",
  "vendors": [
    {
      "vendor_id": "salesforce",
      "estimate_count": 15
    }
  ]
}
```

#### GET /v1/trace/erasure-campaigns/{id}
Get erasure campaign status.

**Path Parameters**:
- `id` (string): Campaign identifier

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Response**:
```json
{
  "id": "camp_123",
  "status": "in_progress",
  "created_at": "2024-01-01T12:00:00Z",
  "completed_at": null,
  "tasks": [
    {
      "vendor_id": "salesforce",
      "status": "completed",
      "last_update": "2024-01-01T12:30:00Z",
      "receipt_ref": "sf_receipt_456"
    }
  ]
}
```

#### DELETE /v1/trace/erasure-campaigns/{id}
Cancel erasure campaign.

**Path Parameters**:
- `id` (string): Campaign identifier

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Response**:
```json
{
  "status": "canceled"
}
```

#### POST /v1/trace/erasure-campaigns/tasks/{task_id}/retry
Retry failed erasure task.

**Path Parameters**:
- `task_id` (string): Task identifier

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Response**:
```json
{
  "status": "retrying"
}
```

### Vendor Management

#### POST /v1/trace/vendors
Register new vendor for erasure.

**Headers**:
```
Authorization: Bearer <token>
```

**Request Body**:
```json
{
  "vendor_id": "salesforce",
  "name": "Salesforce CRM",
  "erasure_api_kind": "rest",
  "auth_config": {
    "type": "oauth2",
    "client_id": "sf_client_123",
    "client_secret": "sf_secret_456"
  }
}
```

**Response**:
```json
{
  "vendor_id": "salesforce",
  "name": "Salesforce CRM",
  "erasure_api_kind": "rest",
  "auth_config": { "type": "oauth2" },
  "created_at": "2024-01-01T00:00:00Z",
  "updated_at": "2024-01-01T00:00:00Z"
}
```

#### GET /v1/trace/vendors
List registered vendors.

**Headers**:
```
Authorization: Bearer <token>
```

**Response**:
```json
{
  "vendors": [
    {
      "vendor_id": "salesforce",
      "name": "Salesforce CRM",
      "erasure_api_kind": "rest",
      "created_at": "2024-01-01T00:00:00Z"
    }
  ]
}
```

#### PUT /v1/trace/vendors/{vendor_id}
Update vendor configuration.

**Path Parameters**:
- `vendor_id` (string): Vendor identifier

**Headers**:
```
Authorization: Bearer <token>
```

**Request Body**:
```json
{
  "name": "Salesforce CRM Updated",
  "erasure_api_kind": "rest",
  "auth_config": {
    "type": "oauth2",
    "client_id": "sf_client_new"
  }
}
```

**Response**:
```json
{
  "vendor_id": "salesforce",
  "name": "Salesforce CRM Updated",
  "erasure_api_kind": "rest",
  "updated_at": "2024-01-01T12:00:00Z"
}
```

#### GET /v1/trace/vendors/{vendor_id}
Get vendor details.

**Path Parameters**:
- `vendor_id` (string): Vendor identifier

**Headers**:
```
Authorization: Bearer <token>
```

**Response**:
```json
{
  "vendor_id": "salesforce",
  "name": "Salesforce CRM",
  "erasure_api_kind": "rest",
  "auth_config": { "type": "oauth2" },
  "created_at": "2024-01-01T00:00:00Z",
  "updated_at": "2024-01-01T00:00:00Z"
}
```

### Retention Policies

#### PUT /v1/trace/retention
Update data retention policy.

**Headers**:
```
Authorization: Bearer <token>
X-Tenant-ID: <tenant_id>
```

**Request Body**:
```json
{
  "path": "user.email",
  "keep_days": 365,
  "action": "delete"
}
```

**Response**:
```json
{
  "status": "updated"
}
```

---

## Error Responses

All APIs return consistent error responses in this format:

```json
{
  "code": "ERROR_CODE",
  "message": "Human readable error message"
}
```

### Common Error Codes

- `BAD_REQUEST` (400) - Invalid request parameters
- `UNAUTHORIZED` (401) - Authentication required or invalid
- `FORBIDDEN` (403) - Access denied
- `NOT_FOUND` (404) - Resource not found
- `VALIDATION_ERROR` (422) - Request validation failed
- `INTERNAL_ERROR` (500) - Server error
- `NOT_IMPLEMENTED` (501) - Feature not yet implemented
- `SERVICE_UNAVAILABLE` (503) - Service temporarily unavailable

---

## Rate Limits

All APIs implement rate limiting:

- **Default**: 1000 requests per minute per tenant
- **Burst**: Up to 2000 requests allowed temporarily
- **Headers**: Rate limit information included in response headers:
  ```
  X-RateLimit-Limit: 1000
  X-RateLimit-Remaining: 995
  X-RateLimit-Reset: 1640995260
  ```

---

## Service Discovery

Each service exposes standard health endpoints:

- `GET /health` - Basic health check
- `GET /ready` - Readiness check (includes dependencies)
- `GET /metrics` - Prometheus metrics (port 9090)

---

## Security Considerations

1. **Always use HTTPS** in production
2. **Validate tenant_id** matches authenticated user
3. **Rate limiting** prevents abuse
4. **Audit logging** tracks all API access
5. **Token expiration** enforced for security
6. **Input validation** prevents injection attacks

---

## Support

For API support:
- Check service health endpoints first
- Review error codes and messages
- Verify authentication headers
- Check rate limit headers
- Validate request format against examples
