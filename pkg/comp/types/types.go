package types

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

type JSONB map[string]interface{}

func (j JSONB) Value() (driver.Value, error) {
	return json.Marshal(j)
}

func (j *JSONB) Scan(value interface{}) error {
	if value == nil {
		*j = JSONB{}
		return nil
	}
	bytes, ok := value.([]byte)
	if !ok {
		return fmt.Errorf("cannot scan %T into JSONB", value)
	}
	return json.Unmarshal(bytes, j)
}

type Framework struct {
	ID        string    `json:"id" db:"id"`
	Key       string    `json:"key" db:"key"`
	Name      string    `json:"name" db:"name"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type Control struct {
	ID          string    `json:"id" db:"id"`
	Key         string    `json:"key" db:"key"`
	Title       string    `json:"title" db:"title"`
	Kind        string    `json:"kind" db:"kind"`
	Description string    `json:"description" db:"description"`
	Mapping     JSONB     `json:"mapping" db:"mapping"`
	Policy      JSONB     `json:"policy" db:"policy"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

type ControlStatus struct {
	ID          int64     `json:"id" db:"id"`
	ControlID   string    `json:"control_id" db:"control_id"`
	TenantID    string    `json:"tenant_id" db:"tenant_id"`
	Status      string    `json:"status" db:"status"`
	Severity    string    `json:"severity" db:"severity"`
	LastRun     time.Time `json:"last_run" db:"last_run"`
	NextDue     *time.Time `json:"next_due" db:"next_due"`
	EvidenceIDs JSONB     `json:"evidence_ids" db:"evidence_ids"`
	Message     string    `json:"message" db:"message"`
	CreatedAt   time.Time `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time `json:"updated_at" db:"updated_at"`
}

type Policy struct {
	ID        string    `json:"id" db:"id"`
	TenantID  string    `json:"tenant_id" db:"tenant_id"`
	PackKey   string    `json:"pack_key" db:"pack_key"`
	Version   int       `json:"version" db:"version"`
	JSON      JSONB     `json:"json" db:"json"`
	Active    bool      `json:"active" db:"active"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type Violation struct {
	ID         string    `json:"id" db:"id"`
	ControlID  string    `json:"control_id" db:"control_id"`
	TenantID   string    `json:"tenant_id" db:"tenant_id"`
	DetectedAt time.Time `json:"detected_at" db:"detected_at"`
	Status     string    `json:"status" db:"status"`
	TicketRef  *string   `json:"ticket_ref" db:"ticket_ref"`
	Details    JSONB     `json:"details" db:"details"`
	CreatedAt  time.Time `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time `json:"updated_at" db:"updated_at"`
}

type Evidence struct {
	ID          string     `json:"id" db:"id"`
	TenantID    string     `json:"tenant_id" db:"tenant_id"`
	Kind        string     `json:"kind" db:"kind"`
	Source      string     `json:"source" db:"source"`
	CapturedAt  time.Time  `json:"captured_at" db:"captured_at"`
	HashSHA256  []byte     `json:"hash_sha256" db:"hash_sha256"`
	Bytes       int        `json:"bytes" db:"bytes"`
	URL         string     `json:"url" db:"url"`
	Meta        JSONB      `json:"meta" db:"meta"`
	ExpiresAt   *time.Time `json:"expires_at" db:"expires_at"`
	CreatedAt   time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at" db:"updated_at"`
}

type AuditPack struct {
	ID           string    `json:"id" db:"id"`
	TenantID     string    `json:"tenant_id" db:"tenant_id"`
	FrameworkKey string    `json:"framework_key" db:"framework_key"`
	PeriodStart  time.Time `json:"period_start" db:"period_start"`
	PeriodEnd    time.Time `json:"period_end" db:"period_end"`
	URLZIP       string    `json:"url_zip" db:"url_zip"`
	URLPDF       string    `json:"url_pdf" db:"url_pdf"`
	HashSHA256   []byte    `json:"hash_sha256" db:"hash_sha256"`
	Anchored     bool      `json:"anchored" db:"anchored"`
	AnchorRef    *string   `json:"anchor_ref" db:"anchor_ref"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

type Vendor struct {
	ID        string    `json:"id" db:"id"`
	TenantID  string    `json:"tenant_id" db:"tenant_id"`
	Name      string    `json:"name" db:"name"`
	DPAURL    *string   `json:"dpa_url" db:"dpa_url"`
	Regions   JSONB     `json:"regions" db:"regions"`
	Purposes  JSONB     `json:"purposes" db:"purposes"`
	RiskLevel string    `json:"risk_level" db:"risk_level"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type DPIA struct {
	ID         string     `json:"id" db:"id"`
	TenantID   string     `json:"tenant_id" db:"tenant_id"`
	VendorID   string     `json:"vendor_id" db:"vendor_id"`
	Assessment JSONB      `json:"assessment" db:"assessment"`
	ApprovedBy *string    `json:"approved_by" db:"approved_by"`
	ApprovedAt *time.Time `json:"approved_at" db:"approved_at"`
	CreatedAt  time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at" db:"updated_at"`
}

type AuditorSession struct {
	ID        string    `json:"id" db:"id"`
	TenantID  string    `json:"tenant_id" db:"tenant_id"`
	Scope     JSONB     `json:"scope" db:"scope"`
	TokenHash []byte    `json:"-" db:"token_hash"`
	ExpiresAt time.Time `json:"expires_at" db:"expires_at"`
	CreatedBy string    `json:"created_by" db:"created_by"`
	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

type FrameworkCoverage struct {
	FrameworkKey string  `json:"framework_key"`
	Name         string  `json:"name"`
	CoveragePct  float64 `json:"coverage_pct"`
	PassingCount int     `json:"passing_count"`
	TotalCount   int     `json:"total_count"`
}

type ComplianceSummary struct {
	Scores          map[string]float64 `json:"scores"`
	OpenViolations  int                `json:"open_violations"`
	NextExpiries    []Evidence         `json:"next_expiries"`
	LastUpdated     time.Time          `json:"last_updated"`
}

type ControlWithStatus struct {
	Control
	Status      string     `json:"status,omitempty"`
	Severity    string     `json:"severity,omitempty"`
	LastRun     *time.Time `json:"last_run,omitempty"`
	NextDue     *time.Time `json:"next_due,omitempty"`
	EvidenceIDs []string   `json:"evidence_ids,omitempty"`
	Message     string     `json:"message,omitempty"`
}

type CollectEvidenceRequest struct {
	CollectorKey string                 `json:"collector_key"`
	Params       map[string]interface{} `json:"params,omitempty"`
}

type CollectEvidenceResponse struct {
	EvidenceID string `json:"evidence_id"`
	URL        string `json:"url"`
	Hash       string `json:"hash"`
}

type PreflightRequest struct {
	Change string                 `json:"change"`
	Env    string                 `json:"env"`
	Params map[string]interface{} `json:"params"`
}

type PreflightResponse struct {
	Decision string   `json:"decision"`
	Reasons  []string `json:"reasons"`
}

type CreateAuditPackRequest struct {
	Framework string     `json:"framework"`
	Since     *time.Time `json:"since,omitempty"`
	Until     *time.Time `json:"until,omitempty"`
}

type CreateAuditPackResponse struct {
	PackID    string  `json:"pack_id"`
	URLPDF    string  `json:"url_pdf"`
	URLZIP    string  `json:"url_zip"`
	Hash      string  `json:"hash"`
	Anchored  bool    `json:"anchored"`
	AnchorRef *string `json:"anchor_ref,omitempty"`
}

type CreateAuditorSessionRequest struct {
	Scope     map[string]interface{} `json:"scope"`
	ExpiresAt time.Time              `json:"expires_at"`
}

type CreateAuditorSessionResponse struct {
	SessionID string `json:"session_id"`
	MagicLink string `json:"magic_link"`
	ExpiresAt time.Time `json:"expires_at"`
}

type PolicyPack struct {
	PolicyKey   string       `json:"policy_key"`
	Description string       `json:"description,omitempty"`
	Rules       []PolicyRule `json:"rules"`
}

type PolicyRule struct {
	When    map[string]interface{} `json:"when"`
	Require []string              `json:"require"`
}

type PolicyEvaluation struct {
	Pass    bool     `json:"pass"`
	Reasons []string `json:"reasons"`
}

type ControlResult struct {
	Pass        bool      `json:"pass"`
	Status      string    `json:"status"`
	Severity    string    `json:"severity"`
	Message     string    `json:"message"`
	EvidenceIDs []string  `json:"evidence_ids"`
	RunAt       time.Time `json:"run_at"`
}