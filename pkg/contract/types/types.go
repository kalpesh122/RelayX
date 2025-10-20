package types

import (
	"encoding/json"
	"time"
)

// Schema represents a registered event schema
type Schema struct {
	ID        string    `json:"id" db:"id"`
	TenantID  string    `json:"tenant_id" db:"tenant_id"`
	Type      string    `json:"type" db:"type"`
	Format    string    `json:"format" db:"format"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

// SchemaVersion represents a versioned schema
type SchemaVersion struct {
	ID            string          `json:"id" db:"id"`
	SchemaID      string          `json:"schema_id" db:"schema_id"`
	Version       int             `json:"version" db:"version"`
	JSON          json.RawMessage `json:"json" db:"json"`
	Compatibility string          `json:"compatibility" db:"compatibility"`
	CreatedAt     time.Time       `json:"created_at" db:"created_at"`
}

// VersionMap represents field transformations between schema versions
type VersionMap struct {
	ID          string          `json:"id" db:"id"`
	FromVersion int             `json:"from_version" db:"from_version"`
	ToVersion   int             `json:"to_version" db:"to_version"`
	SchemaID    string          `json:"schema_id" db:"schema_id"`
	MapJSON     json.RawMessage `json:"map_json" db:"map_json"`
	CreatedAt   time.Time       `json:"created_at" db:"created_at"`
}

// MapSpec defines transformation operations
type MapSpec struct {
	Rename   map[string]string      `json:"rename,omitempty"`   // old_path -> new_path
	Defaults map[string]interface{} `json:"defaults,omitempty"` // path -> default_value
	Coerce   map[string]string      `json:"coerce,omitempty"`   // path -> target_type
}

// ConsumerContract defines what schema versions a consumer accepts
type ConsumerContract struct {
	ID             string          `json:"id" db:"id"`
	TenantID       string          `json:"tenant_id" db:"tenant_id"`
	SubscriptionID string          `json:"subscription_id" db:"subscription_id"`
	SchemaID       string          `json:"schema_id" db:"schema_id"`
	AcceptMin      int             `json:"accept_min" db:"accept_min"`
	AcceptMax      int             `json:"accept_max" db:"accept_max"`
	Constraints    json.RawMessage `json:"constraints" db:"constraints"`
	CreatedAt      time.Time       `json:"created_at" db:"created_at"`
}

// Constraints defines validation constraints
type Constraints struct {
	Required []string                  `json:"required,omitempty"` // required field paths
	MaxBytes int                       `json:"max_bytes,omitempty"`
	Enums    map[string][]interface{}   `json:"enums,omitempty"` // path -> allowed values
}

// ContractPolicy defines validation behavior for a subscription
type ContractPolicy struct {
	SubscriptionID       string     `json:"subscription_id" db:"subscription_id"`
	Mode                 string     `json:"mode" db:"mode"`
	ActiveSchemaVersion  int        `json:"active_schema_version" db:"active_schema_version"`
	MapID                *string    `json:"map_id" db:"map_id"`
	ShadowEndpoint       *string    `json:"shadow_endpoint" db:"shadow_endpoint"`
	UpdatedAt            time.Time  `json:"updated_at" db:"updated_at"`
}

// ValidationMode constants
const (
	ModeEnforce = "enforce"
	ModeAutofix = "autofix"
	ModeWarn    = "warn"
	ModeShadow  = "shadow"
)

// Canary represents a gradual schema rollout
type Canary struct {
	ID             string          `json:"id" db:"id"`
	SubscriptionID string          `json:"subscription_id" db:"subscription_id"`
	TargetVersion  int             `json:"target_version" db:"target_version"`
	Steps          json.RawMessage `json:"steps" db:"steps"`
	StepIndex      int             `json:"step_index" db:"step_index"`
	Status         string          `json:"status" db:"status"`
	Thresholds     json.RawMessage `json:"thresholds" db:"thresholds"`
	CreatedAt      time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at" db:"updated_at"`
}

// CanaryStep defines a rollout step
type CanaryStep struct {
	Percent    int `json:"pct"`        // percentage of traffic
	DurationS  int `json:"duration_s"` // step duration in seconds
}

// CanaryThresholds defines rollback conditions
type CanaryThresholds struct {
	MaxErrorPct float64 `json:"max_error_pct"`
	MinSample   int     `json:"min_sample,omitempty"`
}

// CanaryStatus constants
const (
	CanaryRunning    = "running"
	CanaryCompleted  = "completed"
	CanaryRolledBack = "rolled_back"
	CanaryPaused     = "paused"
)

// SimJob represents a schema validation simulation
type SimJob struct {
	ID         string          `json:"id" db:"id"`
	TenantID   string          `json:"tenant_id" db:"tenant_id"`
	SchemaID   string          `json:"schema_id" db:"schema_id"`
	Version    int             `json:"version" db:"version"`
	Since      *time.Time      `json:"since" db:"since"`
	Until      *time.Time      `json:"until" db:"until"`
	SampleRate float64         `json:"sample_rate" db:"sample_rate"`
	Status     string          `json:"status" db:"status"`
	Report     json.RawMessage `json:"report" db:"report"`
	CreatedAt  time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time       `json:"updated_at" db:"updated_at"`
}

// SimReport contains simulation results
type SimReport struct {
	BreakPct       float64             `json:"break_pct"`
	Sample         int                 `json:"sample"`
	Counts         map[string]int      `json:"counts"`
	TopViolations  []ViolationSummary  `json:"top_violations"`
}

// ViolationSummary summarizes validation failures
type ViolationSummary struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// SimStatus constants
const (
	SimRunning   = "running"
	SimCompleted = "completed"
	SimFailed    = "failed"
)

// ContractMetrics represents validation metrics
type ContractMetrics struct {
	ID             int64     `json:"id" db:"id"`
	SubscriptionID string    `json:"subscription_id" db:"subscription_id"`
	Timestamp      time.Time `json:"ts" db:"ts"`
	Total          int       `json:"total" db:"total"`
	OK             int       `json:"ok" db:"ok"`
	Autofixed      int       `json:"autofixed" db:"autofixed"`
	Warned         int       `json:"warned" db:"warned"`
	Blocked        int       `json:"blocked" db:"blocked"`
	CreatedAt      time.Time `json:"created_at" db:"created_at"`
}

// ShadowQueueItem represents a queued shadow delivery
type ShadowQueueItem struct {
	ID             int64           `json:"id" db:"id"`
	SubscriptionID string          `json:"subscription_id" db:"subscription_id"`
	EndpointURL    string          `json:"endpoint_url" db:"endpoint_url"`
	Headers        json.RawMessage `json:"headers" db:"headers"`
	Payload        json.RawMessage `json:"payload" db:"payload"`
	SchemaVersion  int             `json:"schema_version" db:"schema_version"`
	Status         string          `json:"status" db:"status"`
	CreatedAt      time.Time       `json:"created_at" db:"created_at"`
	ProcessedAt    *time.Time      `json:"processed_at" db:"processed_at"`
}

// ShadowStatus constants
const (
	ShadowPending    = "pending"
	ShadowProcessing = "processing"
	ShadowCompleted  = "completed"
	ShadowFailed     = "failed"
)

// ValidationResult represents the outcome of schema validation
type ValidationResult struct {
	Valid        bool                   `json:"valid"`
	Violations   []ValidationViolation  `json:"violations,omitempty"`
	Payload      json.RawMessage        `json:"payload,omitempty"` // transformed payload if autofix
}

// ValidationViolation represents a schema validation error
type ValidationViolation struct {
	Path    string `json:"path"`
	Message string `json:"message"`
	Rule    string `json:"rule"`
	Value   string `json:"value,omitempty"`
}

// ValidationDecision represents the enforcement decision
type ValidationDecision struct {
	Action    string          `json:"action"`    // ok, autofix, warn, block
	Payload   json.RawMessage `json:"payload"`   // potentially transformed
	Reason    string          `json:"reason"`    
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// ValidationAction constants
const (
	ActionOK      = "ok"
	ActionAutofix = "autofix"
	ActionWarn    = "warn"
	ActionBlock   = "block"
)

// ActiveContract combines policy and contract info
type ActiveContract struct {
	SubscriptionID      string          `json:"subscription_id"`
	TenantID            string          `json:"tenant_id"`
	SchemaType          string          `json:"schema_type"`
	Mode                string          `json:"mode"`
	ActiveSchemaVersion int             `json:"active_schema_version"`
	AcceptMin           int             `json:"accept_min"`
	AcceptMax           int             `json:"accept_max"`
	Constraints         json.RawMessage `json:"constraints"`
	ShadowEndpoint      *string         `json:"shadow_endpoint"`
	MapID               *string         `json:"map_id"`
}

// CreateSchemaRequest for API
type CreateSchemaRequest struct {
	Type          string          `json:"type" binding:"required"`
	Format        string          `json:"format"`
	JSONSchema    json.RawMessage `json:"json_schema" binding:"required"`
	Compatibility string          `json:"compatibility"`
}

// CreateSchemaResponse for API
type CreateSchemaResponse struct {
	SchemaID string `json:"schema_id"`
	Version  int    `json:"version"`
}

// CreateVersionRequest for API
type CreateVersionRequest struct {
	Version       int             `json:"version" binding:"required"`
	JSONSchema    json.RawMessage `json:"json_schema" binding:"required"`
	Compatibility string          `json:"compatibility" binding:"required"`
}

// CreateVersionMapRequest for API
type CreateVersionMapRequest struct {
	SchemaID    string  `json:"schema_id" binding:"required"`
	FromVersion int     `json:"from_version" binding:"required"`
	ToVersion   int     `json:"to_version" binding:"required"`
	Map         MapSpec `json:"map" binding:"required"`
}

// CreateConsumerRequest for API
type CreateConsumerRequest struct {
	SubscriptionID string       `json:"subscription_id" binding:"required"`
	SchemaID       string       `json:"schema_id" binding:"required"`
	AcceptMin      int          `json:"accept_min" binding:"required"`
	AcceptMax      int          `json:"accept_max" binding:"required"`
	Constraints    *Constraints `json:"constraints,omitempty"`
}

// UpdatePolicyRequest for API
type UpdatePolicyRequest struct {
	Mode                string  `json:"mode" binding:"required"`
	ActiveSchemaVersion int     `json:"active_schema_version" binding:"required"`
	MapID               *string `json:"map_id,omitempty"`
	ShadowEndpoint      *string `json:"shadow_endpoint,omitempty"`
}

// CreateCanaryRequest for API
type CreateCanaryRequest struct {
	SubscriptionID string             `json:"subscription_id" binding:"required"`
	TargetVersion  int                `json:"target_version" binding:"required"`
	Steps          []CanaryStep       `json:"steps,omitempty"`
	Thresholds     *CanaryThresholds  `json:"thresholds,omitempty"`
}

// CreateSimRequest for API
type CreateSimRequest struct {
	SchemaID   string     `json:"schema_id" binding:"required"`
	Version    int        `json:"version" binding:"required"`
	Since      *time.Time `json:"since,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
	SampleRate *float64   `json:"sample_rate,omitempty"`
}

// ContractReport for API
type ContractReport struct {
	Window        string                 `json:"window"`
	Totals        map[string]int         `json:"totals"`
	ErrorRatePct  float64                `json:"error_rate_pct"`
	ActiveVersion int                    `json:"active_version"`
	Mode          string                 `json:"mode"`
	TopFailures   []ViolationSummary     `json:"top_failures,omitempty"`
}