package trustmesh

import (
	"time"
)

// Proof-of-Delivery receipt for verifiable delivery attestation
type PoDReceipt struct {
	ReceiptID      string            `json:"receipt_id" db:"receipt_id"`
	DeliveryID     string            `json:"delivery_id" db:"delivery_id"`
	TenantID       string            `json:"tenant_id" db:"tenant_id"`
	EndpointID     string            `json:"endpoint_id" db:"endpoint_id"`
	EventID        string            `json:"event_id" db:"event_id"`
	
	// Merkle proof data
	BlockHash      string            `json:"block_hash" db:"block_hash"`
	BlockHeight    int64             `json:"block_height" db:"block_height"`
	MerkleRoot     string            `json:"merkle_root" db:"merkle_root"`
	InclusionProof []string          `json:"inclusion_proof" db:"inclusion_proof"`
	LeafIndex      int               `json:"leaf_index" db:"leaf_index"`
	
	// Delivery attestation
	Status         string            `json:"status" db:"status"` // delivered, failed, quarantined
	ResponseCode   *int              `json:"response_code,omitempty" db:"response_code"`
	ResponseBody   *string           `json:"response_body,omitempty" db:"response_body"`
	Headers        map[string]string `json:"headers" db:"headers_json"`
	Attempts       int               `json:"attempts" db:"attempts"`
	
	// Compliance metadata
	Region         string            `json:"region" db:"region"`
	Classification string            `json:"classification" db:"classification"`
	RetentionUntil *time.Time        `json:"retention_until,omitempty" db:"retention_until"`
	
	CreatedAt      time.Time         `json:"created_at" db:"created_at"`
	SealedAt       *time.Time        `json:"sealed_at,omitempty" db:"sealed_at"`
}

// Merkle block containing sealed delivery receipts
type MerkleBlock struct {
	BlockHash     string    `json:"block_hash" db:"block_hash"`
	BlockHeight   int64     `json:"block_height" db:"block_height"`
	PreviousHash  string    `json:"previous_hash" db:"previous_hash"`
	MerkleRoot    string    `json:"merkle_root" db:"merkle_root"`
	ReceiptCount  int       `json:"receipt_count" db:"receipt_count"`
	TenantID      string    `json:"tenant_id" db:"tenant_id"`
	
	// Block metadata
	Timestamp     time.Time `json:"timestamp" db:"timestamp"`
	SealedBy      string    `json:"sealed_by" db:"sealed_by"`
	Signature     string    `json:"signature" db:"signature"`
	Nonce         string    `json:"nonce" db:"nonce"`
	
	CreatedAt     time.Time `json:"created_at" db:"created_at"`
}

// DLP policy for content inspection and transformation
type DLPPolicy struct {
	PolicyID      string            `json:"policy_id" db:"policy_id"`
	TenantID      string            `json:"tenant_id" db:"tenant_id"`
	Name          string            `json:"name" db:"name"`
	Description   string            `json:"description" db:"description"`
	
	// Policy configuration
	Enabled       bool              `json:"enabled" db:"enabled"`
	Priority      int               `json:"priority" db:"priority"`
	Conditions    []DLPCondition    `json:"conditions" db:"conditions_json"`
	Actions       []DLPAction       `json:"actions" db:"actions_json"`
	
	// Scope
	EndpointIDs   []string          `json:"endpoint_ids" db:"endpoint_ids"`
	EventTypes    []string          `json:"event_types" db:"event_types"`
	Regions       []string          `json:"regions" db:"regions"`
	
	CreatedAt     time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at" db:"updated_at"`
}

// DLP condition for content matching
type DLPCondition struct {
	Type      string      `json:"type"`      // regex, keyword, pii, credit_card, etc.
	Field     string      `json:"field"`     // payload, headers, query
	Pattern   string      `json:"pattern"`   // regex or keyword
	Operator  string      `json:"operator"`  // contains, matches, equals
	Options   interface{} `json:"options"`   // type-specific options
}

// DLP action for policy violations
type DLPAction struct {
	Type      string      `json:"type"`      // block, redact, quarantine, transform
	Target    string      `json:"target"`    // field to act on
	Options   interface{} `json:"options"`   // action-specific options
}

// BYOK tenant key for envelope encryption
type BYOKKey struct {
	KeyID         string            `json:"key_id" db:"key_id"`
	TenantID      string            `json:"tenant_id" db:"tenant_id"`
	Name          string            `json:"name" db:"name"`
	Description   string            `json:"description" db:"description"`
	
	// Key management
	KMSProvider   string            `json:"kms_provider" db:"kms_provider"` // aws-kms, gcp-kms, azure-kv, hashicorp-vault
	KMSKeyID      string            `json:"kms_key_id" db:"kms_key_id"`
	KMSRegion     string            `json:"kms_region" db:"kms_region"`
	Credentials   map[string]string `json:"-" db:"credentials_enc"` // encrypted credentials
	
	// Key metadata
	KeyVersion    int               `json:"key_version" db:"key_version"`
	Algorithm     string            `json:"algorithm" db:"algorithm"`
	KeySize       int               `json:"key_size" db:"key_size"`
	RotationDays  int               `json:"rotation_days" db:"rotation_days"`
	
	Status        string            `json:"status" db:"status"`
	ExpiresAt     *time.Time        `json:"expires_at,omitempty" db:"expires_at"`
	CreatedAt     time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time         `json:"updated_at" db:"updated_at"`
}

// Residency policy for data location compliance
type ResidencyPolicy struct {
	PolicyID      string    `json:"policy_id" db:"policy_id"`
	TenantID      string    `json:"tenant_id" db:"tenant_id"`
	Name          string    `json:"name" db:"name"`
	
	// Regional constraints
	AllowedRegions []string `json:"allowed_regions" db:"allowed_regions"`
	BlockedRegions []string `json:"blocked_regions" db:"blocked_regions"`
	DefaultRegion  string   `json:"default_region" db:"default_region"`
	
	// Routing rules
	EndpointIDs    []string `json:"endpoint_ids" db:"endpoint_ids"`
	EventTypes     []string `json:"event_types" db:"event_types"`
	PinToRegion    bool     `json:"pin_to_region" db:"pin_to_region"`
	
	Enabled        bool     `json:"enabled" db:"enabled"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time `json:"updated_at" db:"updated_at"`
}

// Quarantined delivery for compliance review
type QuarantinedDelivery struct {
	DeliveryID     string            `json:"delivery_id" db:"delivery_id"`
	TenantID       string            `json:"tenant_id" db:"tenant_id"`
	EndpointID     string            `json:"endpoint_id" db:"endpoint_id"`
	EventID        string            `json:"event_id" db:"event_id"`
	
	// Quarantine reason
	Reason         string            `json:"reason" db:"reason"`
	PolicyID       string            `json:"policy_id" db:"policy_id"`
	Violations     []string          `json:"violations" db:"violations_json"`
	
	// Original data
	Payload        []byte            `json:"-" db:"payload_enc"`
	Headers        map[string]string `json:"headers" db:"headers_json"`
	Metadata       map[string]string `json:"metadata" db:"metadata_json"`
	
	// Review workflow
	Status         string            `json:"status" db:"status"` // pending, approved, rejected, expired
	ReviewedBy     *string           `json:"reviewed_by,omitempty" db:"reviewed_by"`
	ReviewedAt     *time.Time        `json:"reviewed_at,omitempty" db:"reviewed_at"`
	ReviewNotes    *string           `json:"review_notes,omitempty" db:"review_notes"`
	
	ExpiresAt      time.Time         `json:"expires_at" db:"expires_at"`
	CreatedAt      time.Time         `json:"created_at" db:"created_at"`
}

// Egress control rule for outbound filtering
type EgressControlRule struct {
	RuleID         string            `json:"rule_id" db:"rule_id"`
	TenantID       string            `json:"tenant_id" db:"tenant_id"`
	Name           string            `json:"name" db:"name"`
	Description    string            `json:"description" db:"description"`
	
	// Rule matching
	EndpointIDs    []string          `json:"endpoint_ids" db:"endpoint_ids"`
	Destinations   []string          `json:"destinations" db:"destinations"` // domain patterns
	IPAllowlist    []string          `json:"ip_allowlist" db:"ip_allowlist"`
	IPBlocklist    []string          `json:"ip_blocklist" db:"ip_blocklist"`
	
	// mTLS requirements
	RequireMTLS    bool              `json:"require_mtls" db:"require_mtls"`
	ClientCertPEM  string            `json:"-" db:"client_cert_pem"`
	ClientKeyPEM   string            `json:"-" db:"client_key_pem"`
	CACertPEM      string            `json:"-" db:"ca_cert_pem"`
	
	// Action
	Action         string            `json:"action" db:"action"` // allow, deny, inspect
	Priority       int               `json:"priority" db:"priority"`
	
	Enabled        bool              `json:"enabled" db:"enabled"`
	CreatedAt      time.Time         `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at" db:"updated_at"`
}

// Audit log entry for compliance tracking
type AuditLogEntry struct {
	EntryID        string            `json:"entry_id" db:"entry_id"`
	TenantID       string            `json:"tenant_id" db:"tenant_id"`
	UserID         *string           `json:"user_id,omitempty" db:"user_id"`
	
	// Event details
	EventType      string            `json:"event_type" db:"event_type"`
	ResourceType   string            `json:"resource_type" db:"resource_type"`
	ResourceID     string            `json:"resource_id" db:"resource_id"`
	Action         string            `json:"action" db:"action"`
	
	// Context
	Metadata       map[string]string `json:"metadata" db:"metadata_json"`
	IPAddress      string            `json:"ip_address" db:"ip_address"`
	UserAgent      string            `json:"user_agent" db:"user_agent"`
	Source         string            `json:"source" db:"source"`
	
	// Outcome
	Status         string            `json:"status" db:"status"`
	ErrorMessage   *string           `json:"error_message,omitempty" db:"error_message"`
	
	Timestamp      time.Time         `json:"timestamp" db:"timestamp"`
}