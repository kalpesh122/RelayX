package types

import (
	"time"
)

// TraceGraph API types

// LookupRequest represents an identity lookup request
type LookupRequest struct {
	Identity IdentityRef `json:"identity" binding:"required"`
	Since    *time.Time  `json:"since,omitempty"`
	Until    *time.Time  `json:"until,omitempty"`
}

// IdentityRef represents an identity reference
type IdentityRef struct {
	Kind  string `json:"kind" binding:"required"`  // email, user_id, phone, custom
	Value string `json:"value" binding:"required"` // cleartext or base64 token
}

// LookupResponse represents the response to a lookup request
type LookupResponse struct {
	Vendors []VendorLineage `json:"vendors"`
}

// VendorLineage represents lineage information for a vendor
type VendorLineage struct {
	VendorID  string    `json:"vendor_id"`
	Name      string    `json:"name"`
	Count     int64     `json:"count"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Paths     []string  `json:"paths"`
}

// FieldMapRequest represents a field mapping request
type FieldMapRequest struct {
	Path  string     `json:"path" binding:"required"`
	Since *time.Time `json:"since,omitempty"`
	Until *time.Time `json:"until,omitempty"`
}

// FieldMapResponse represents field mapping results
type FieldMapResponse struct {
	Vendors       []VendorUsage       `json:"vendors"`
	Subscriptions []SubscriptionUsage `json:"subscriptions"`
}

// VendorUsage represents vendor usage count
type VendorUsage struct {
	VendorID string `json:"vendor_id"`
	Count    int64  `json:"count"`
}

// SubscriptionUsage represents subscription usage count
type SubscriptionUsage struct {
	SubscriptionID string `json:"subscription_id"`
	Count          int64  `json:"count"`
}

// CreateCampaignRequest represents an erasure campaign creation request
type CreateCampaignRequest struct {
	Identity IdentityRef `json:"identity" binding:"required"`
	Since    *time.Time  `json:"since,omitempty"`
	Until    *time.Time  `json:"until,omitempty"`
	DryRun   bool        `json:"dry_run,omitempty"`
}

// CreateCampaignResponse represents the response to campaign creation
type CreateCampaignResponse struct {
	CampaignID string            `json:"campaign_id"`
	Vendors    []VendorEstimate  `json:"vendors"`
}

// VendorEstimate represents estimated record count for a vendor
type VendorEstimate struct {
	VendorID      string `json:"vendor_id"`
	EstimateCount int64  `json:"estimate_count"`
}

// CampaignStatusResponse represents campaign status
type CampaignStatusResponse struct {
	ID          string      `json:"id"`
	Status      string      `json:"status"`
	CreatedAt   time.Time   `json:"created_at"`
	CompletedAt *time.Time  `json:"completed_at,omitempty"`
	Tasks       []TaskInfo  `json:"tasks"`
}

// TaskInfo represents erasure task information
type TaskInfo struct {
	VendorID     string                 `json:"vendor_id"`
	Status       string                 `json:"status"`
	LastUpdate   time.Time              `json:"last_update"`
	ReceiptRef   map[string]interface{} `json:"receipt_ref,omitempty"`
}

// CreateVendorRequest represents vendor creation request
type CreateVendorRequest struct {
	VendorID       string                 `json:"vendor_id" binding:"required"`
	Name           string                 `json:"name" binding:"required"`
	ErasureAPIKind string                 `json:"erasure_api_kind" binding:"required"`
	AuthConfig     map[string]interface{} `json:"auth_config,omitempty"`
}

// VendorResponse represents vendor information
type VendorResponse struct {
	VendorID       string                 `json:"vendor_id"`
	Name           string                 `json:"name"`
	ErasureAPIKind string                 `json:"erasure_api_kind"`
	AuthConfig     map[string]interface{} `json:"auth_config,omitempty"`
	CreatedAt      time.Time              `json:"created_at"`
	UpdatedAt      time.Time              `json:"updated_at"`
}

// CreateEndpointMappingRequest represents endpoint mapping creation
type CreateEndpointMappingRequest struct {
	EndpointID string `json:"endpoint_id" binding:"required"`
	VendorID   string `json:"vendor_id" binding:"required"`
}

// RetentionPolicyRequest represents retention policy configuration
type RetentionPolicyRequest struct {
	Path     string `json:"path" binding:"required"`
	KeepDays int    `json:"keep_days" binding:"required"`
	Action   string `json:"action" binding:"required"` // prune, mask, crypto_erase
}

// ErrorResponse represents API error response
type ErrorResponse struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// StatusResponse represents simple status response
type StatusResponse struct {
	Status string `json:"status"`
}

// Validation constants
const (
	// Identity kinds
	IdentityKindEmail      = "email"
	IdentityKindUserID     = "user_id"
	IdentityKindPhone      = "phone"
	IdentityKindCustomerID = "customer_id"
	IdentityKindCustom     = "custom"

	// Campaign statuses
	CampaignStatusRunning   = "running"
	CampaignStatusCompleted = "completed"
	CampaignStatusCanceled  = "canceled"
	CampaignStatusFailed    = "failed"

	// Task statuses
	TaskStatusPending   = "pending"
	TaskStatusInflight  = "inflight"
	TaskStatusCompleted = "completed"
	TaskStatusNotFound  = "not_found"
	TaskStatusException = "exception"
	TaskStatusCanceled  = "canceled"

	// Connector types
	ConnectorHTTPTemplate = "http_template"
	ConnectorWebhook      = "webhook"
	ConnectorNoop         = "noop"

	// Retention actions
	RetentionActionPrune      = "prune"
	RetentionActionMask       = "mask"
	RetentionActionCryptoErase = "crypto_erase"
)

// ValidateIdentityKind validates an identity kind
func ValidateIdentityKind(kind string) bool {
	switch kind {
	case IdentityKindEmail, IdentityKindUserID, IdentityKindPhone, IdentityKindCustomerID, IdentityKindCustom:
		return true
	default:
		return false
	}
}

// ValidateConnectorType validates a connector type
func ValidateConnectorType(connType string) bool {
	switch connType {
	case ConnectorHTTPTemplate, ConnectorWebhook, ConnectorNoop:
		return true
	default:
		return false
	}
}

// ValidateRetentionAction validates a retention action
func ValidateRetentionAction(action string) bool {
	switch action {
	case RetentionActionPrune, RetentionActionMask, RetentionActionCryptoErase:
		return true
	default:
		return false
	}
}