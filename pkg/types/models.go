package types

import (
	"encoding/json"
	"fmt"
	"time"
)

// =============================================================================
// Core Entity Types
// =============================================================================

// Tenant represents a multi-tenant organization in the RelayX system
type Tenant struct {
	ID        string    `json:"id" db:"id"`                 // Unique tenant identifier
	Name      string    `json:"name" db:"name"`             // Human-readable tenant name
	Status    string    `json:"status" db:"status"`         // active, suspended
	CreatedAt time.Time `json:"created_at" db:"created_at"` // When the tenant was created
}

// Event represents an ingested event that will be processed and delivered
type Event struct {
	ID             string          `json:"id" db:"id"`                                     // Unique event identifier
	TenantID       string          `json:"tenant_id" db:"tenant_id"`                       // Owner tenant
	Type           string          `json:"type" db:"type"`                                 // Event type/category
	Source         string          `json:"source,omitempty" db:"source"`                   // Event source system
	Payload        json.RawMessage `json:"payload" db:"payload"`                           // Event data (JSON)
	PayloadHash    []byte          `json:"-" db:"payload_hash"`                            // Hash for deduplication
	IdempotencyKey *string         `json:"idempotency_key,omitempty" db:"idempotency_key"` // Optional deduplication key
	ReceivedAt     time.Time       `json:"received_at" db:"received_at"`                   // When event was received
}

// Validate ensures the event contains all required fields
func (e *Event) Validate() error {
	if e.ID == "" {
		return fmt.Errorf("event ID is required")
	}
	if e.TenantID == "" {
		return fmt.Errorf("tenant ID is required")
	}
	if e.Type == "" {
		return fmt.Errorf("event type is required")
	}
	if len(e.Payload) == 0 {
		return fmt.Errorf("payload is required")
	}
	return nil
}

// =============================================================================
// Authentication & Authorization Types
// =============================================================================

// APIKey represents authentication credentials for API access
type APIKey struct {
	ID         string     `json:"id" db:"id"`                               // Unique key identifier
	TenantID   string     `json:"tenant_id" db:"tenant_id"`                 // Owner tenant
	Prefix     string     `json:"prefix" db:"prefix"`                       // Key prefix for identification
	SecretHash string     `json:"-" db:"secret_hash"`                       // Never expose in JSON
	Scopes     []string   `json:"scopes" db:"scopes"`                       // Permissions granted
	Name       string     `json:"name,omitempty" db:"name"`                 // Human-readable key name
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`               // When key was created
	LastUsedAt *time.Time `json:"last_used_at,omitempty" db:"last_used_at"` // Last usage timestamp
}

// HasScope checks if the API key has the required scope
func (k *APIKey) HasScope(scope string) bool {
	for _, s := range k.Scopes {
		if s == scope || s == "*" {
			return true
		}
	}
	return false
}

// =============================================================================
// Delivery & Endpoint Types
// =============================================================================

// Endpoint represents a webhook destination for event delivery
type Endpoint struct {
	ID          string          `json:"id" db:"id"`                             // Unique endpoint identifier
	TenantID    string          `json:"tenant_id" db:"tenant_id"`               // Owner tenant
	URL         string          `json:"url" db:"url"`                           // Webhook URL
	AuthType    string          `json:"auth_type" db:"auth_type"`               // none, basic, bearer, headers
	AuthConfig  json.RawMessage `json:"auth_config,omitempty" db:"auth_config"` // Authentication configuration
	TimeoutS    int             `json:"timeout_s" db:"timeout_s"`               // Request timeout in seconds
	Concurrency int             `json:"concurrency" db:"concurrency"`           // Max concurrent requests
	Backoff     *BackoffPolicy  `json:"backoff,omitempty" db:"backoff"`         // Retry behavior
	Status      string          `json:"status" db:"status"`                     // active, disabled
	CreatedAt   time.Time       `json:"created_at" db:"created_at"`             // When endpoint was created
}

// BackoffPolicy defines retry behavior for failed deliveries
type BackoffPolicy struct {
	BaseS       int `json:"base_s"`       // Base delay in seconds
	MaxS        int `json:"max_s"`        // Maximum delay in seconds
	MaxAttempts int `json:"max_attempts"` // Maximum retry attempts
}

// Validate ensures the endpoint configuration is valid
func (e *Endpoint) Validate() error {
	if e.URL == "" {
		return fmt.Errorf("endpoint URL is required")
	}
	if e.TimeoutS < 1 || e.TimeoutS > 30 {
		return fmt.Errorf("timeout must be between 1 and 30 seconds")
	}
	if e.Concurrency < 1 || e.Concurrency > 128 {
		return fmt.Errorf("concurrency must be between 1 and 128")
	}
	return nil
}

// =============================================================================
// Secret Management Types
// =============================================================================

// SecretVersion represents versioned HMAC secrets for webhook signing
type SecretVersion struct {
	ID         string     `json:"id" db:"id"`                           // Unique secret identifier
	TenantID   string     `json:"tenant_id" db:"tenant_id"`             // Owner tenant
	EndpointID string     `json:"endpoint_id" db:"endpoint_id"`         // Associated endpoint
	Version    int        `json:"version" db:"version"`                 // Secret version number
	SecretHash string     `json:"-" db:"secret_hash"`                   // Never expose
	Active     bool       `json:"active" db:"active"`                   // Whether this version is active
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`           // When secret was created
	ExpiresAt  *time.Time `json:"expires_at,omitempty" db:"expires_at"` // Optional expiration
}

// =============================================================================
// Subscription & Routing Types
// =============================================================================

// Subscription defines routing rules for event delivery
type Subscription struct {
	ID           string          `json:"id" db:"id"`                                   // Unique subscription identifier
	TenantID     string          `json:"tenant_id" db:"tenant_id"`                     // Owner tenant
	SinkType     string          `json:"sink_type" db:"sink_type"`                     // webhook, websocket, queue
	EndpointID   *string         `json:"endpoint_id,omitempty" db:"endpoint_id"`       // Associated endpoint (for webhooks)
	QueueCfg     json.RawMessage `json:"queue_cfg,omitempty" db:"queue_cfg"`           // Queue configuration (for queue sinks)
	Topic        string          `json:"topic,omitempty" db:"topic"`                   // Topic for routing (for websocket/queue)
	EventTypes   []string        `json:"event_types" db:"event_types"`                 // Allowed event types
	Filters      json.RawMessage `json:"filters,omitempty" db:"filters"`               // Event filtering rules
	Transform    json.RawMessage `json:"transform,omitempty" db:"transform"`           // Event transformation rules
	ShardKeyPath string          `json:"shard_key_path,omitempty" db:"shard_key_path"` // Path for sharding
	Status       string          `json:"status" db:"status"`                           // active, disabled
	CreatedAt    time.Time       `json:"created_at" db:"created_at"`                   // When subscription was created
}

// Validate ensures the subscription configuration is valid
func (s *Subscription) Validate() error {
	switch s.SinkType {
	case "webhook":
		if s.EndpointID == nil {
			return fmt.Errorf("endpoint_id required for webhook subscriptions")
		}
	case "websocket":
		if s.Topic == "" {
			return fmt.Errorf("topic required for websocket subscriptions")
		}
	case "queue":
		if len(s.QueueCfg) == 0 {
			return fmt.Errorf("queue_cfg required for queue subscriptions")
		}
	default:
		return fmt.Errorf("invalid sink_type: %s", s.SinkType)
	}
	return nil
}

// =============================================================================
// Filtering & Transformation Types
// =============================================================================

// FilterSpec represents event filtering rules
type FilterSpec struct {
	All []FilterCondition `json:"all,omitempty"` // AND conditions (all must match)
	Any []FilterCondition `json:"any,omitempty"` // OR conditions (any can match)
	Not *FilterSpec       `json:"not,omitempty"` // NOT condition (inverse logic)
}

// FilterCondition represents a single filter condition
type FilterCondition struct {
	Path  string      `json:"path"`  // JSON path (e.g., "type", "payload.customer.id")
	Op    string      `json:"op"`    // ==, !=, <, <=, >, >=, in, not_in, contains, starts_with, ends_with
	Value interface{} `json:"value"` // Value to compare against
}

// TransformSpec represents event transformation rules
type TransformSpec struct {
	Pick   []string          `json:"pick,omitempty"`   // Fields to pick from event
	Rename map[string]string `json:"rename,omitempty"` // Field renames (old -> new)
}

// =============================================================================
// Task & Job Types
// =============================================================================

// SchedulerTask represents a task in the durable queue
type SchedulerTask struct {
	ID             int64           `json:"id" db:"id"`                                       // Unique task identifier
	TenantID       string          `json:"tenant_id" db:"tenant_id"`                         // Owner tenant
	Kind           string          `json:"kind" db:"kind"`                                   // delivery_seed, delivery, retry
	EventID        *string         `json:"event_id,omitempty" db:"event_id"`                 // Associated event
	SubscriptionID *string         `json:"subscription_id,omitempty" db:"subscription_id"`   // Associated subscription
	EndpointID     *string         `json:"endpoint_id,omitempty" db:"endpoint_id"`           // Associated endpoint
	AttemptNo      *int            `json:"attempt_no,omitempty" db:"attempt_no"`             // Retry attempt number
	Priority       int             `json:"priority" db:"priority"`                           // Task priority
	DueAt          time.Time       `json:"due_at" db:"due_at"`                               // When task should execute
	Status         string          `json:"status" db:"status"`                               // ready, leased, done
	LeasedBy       *string         `json:"leased_by,omitempty" db:"leased_by"`               // Worker that leased the task
	LeaseExpiresAt *time.Time      `json:"lease_expires_at,omitempty" db:"lease_expires_at"` // When lease expires
	Payload        json.RawMessage `json:"payload,omitempty" db:"payload"`                   // Task-specific data
	CreatedAt      time.Time       `json:"created_at" db:"created_at"`                       // When task was created
}

// =============================================================================
// Delivery & Monitoring Types
// =============================================================================

// DeliveryAttempt records delivery attempts and outcomes
type DeliveryAttempt struct {
	ID              int64     `json:"id" db:"id"`                                       // Unique attempt identifier
	EventID         string    `json:"event_id" db:"event_id"`                           // Associated event
	TenantID        string    `json:"tenant_id" db:"tenant_id"`                         // Owner tenant
	SubscriptionID  string    `json:"subscription_id" db:"subscription_id"`             // Associated subscription
	EndpointID      *string   `json:"endpoint_id,omitempty" db:"endpoint_id"`           // Associated endpoint
	AttemptNo       int       `json:"attempt_no" db:"attempt_no"`                       // Attempt number (1-based)
	Status          string    `json:"status" db:"status"`                               // success, fail, timeout, circuit_open
	HTTPCode        *int      `json:"http_code,omitempty" db:"http_code"`               // HTTP response code
	LatencyMs       *int      `json:"latency_ms,omitempty" db:"latency_ms"`             // Request latency in milliseconds
	ResponseBody    *string   `json:"response_body,omitempty" db:"response_body"`       // Response body snippet
	ResponseHeaders *string   `json:"response_headers,omitempty" db:"response_headers"` // Response headers
	ErrorKind       *string   `json:"error_kind,omitempty" db:"error_kind"`             // Error classification
	ErrorDetail     *string   `json:"error_detail,omitempty" db:"error_detail"`         // Detailed error message
	CreatedAt       time.Time `json:"created_at" db:"created_at"`                       // When attempt was made
}

// =============================================================================
// WebSocket Types
// =============================================================================

// WebSocketMessage represents a message sent over WebSocket
type WebSocketMessage struct {
	Type           string                 `json:"type"`                      // Message type
	EventID        string                 `json:"event_id,omitempty"`        // Associated event
	EventType      string                 `json:"event_type,omitempty"`      // Event type
	Source         string                 `json:"source,omitempty"`          // Event source
	TenantID       string                 `json:"tenant_id,omitempty"`       // Owner tenant
	SubscriptionID string                 `json:"subscription_id,omitempty"` // Associated subscription
	Topic          string                 `json:"topic,omitempty"`           // Message topic
	Payload        map[string]interface{} `json:"payload,omitempty"`         // Message data
	Timestamp      int64                  `json:"timestamp,omitempty"`       // Unix timestamp
	Error          string                 `json:"error,omitempty"`           // Error message
	Message        string                 `json:"message,omitempty"`         // Info message
}

// =============================================================================
// Utility Types
// =============================================================================

// ConnectionParams represents WebSocket connection parameters
type ConnectionParams struct {
	TenantID    string       `json:"tenant_id"`               // Tenant identifier
	Topics      []string     `json:"topics"`                  // Subscribed topics
	EventTypes  []string     `json:"event_types,omitempty"`   // Allowed event types
	Filters     []FilterSpec `json:"filters,omitempty"`       // Event filters
	LastEventID *string      `json:"last_event_id,omitempty"` // Resume from this event
	ClientIP    string       `json:"client_ip"`               // Client IP address
	UserAgent   string       `json:"user_agent"`              // Client user agent
}

// PaginationParams represents common pagination parameters
type PaginationParams struct {
	Limit  int    `json:"limit"`            // Maximum number of items
	Offset int    `json:"offset"`           // Number of items to skip
	Cursor string `json:"cursor,omitempty"` // Pagination cursor
}

// TimeRangeParams represents common time range parameters
type TimeRangeParams struct {
	Since time.Time `json:"since"` // Start time
	Until time.Time `json:"until"` // End time
}
