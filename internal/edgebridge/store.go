package edgebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"hash/fnv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Inbox represents a durable inbox for pull-based delivery
type Inbox struct {
	ID             string `json:"id" db:"id"`
	SubscriptionID string `json:"subscription_id" db:"subscription_id"`
	TenantID       string `json:"tenant_id" db:"tenant_id"`
	Name           string `json:"name" db:"name"`
	Partitions     int    `json:"partitions" db:"partitions"`
	RetentionDays  int    `json:"retention_days" db:"retention_days"`
	MaxInflight    int    `json:"max_inflight" db:"max_inflight"`

	EncryptionEnabled bool   `json:"encryption_enabled" db:"encryption_enabled"`
	KEKId             string `json:"kek_id,omitempty" db:"kek_id"`

	ShardKeyPath   string `json:"shard_key_path" db:"shard_key_path"`
	MaxMessageSize int    `json:"max_message_size" db:"max_message_size"`
	Status         string `json:"status" db:"status"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// Message represents a message in an inbox
type Message struct {
	ID        int64  `json:"id" db:"id"`
	InboxID   string `json:"inbox_id" db:"inbox_id"`
	Partition int    `json:"partition" db:"partition"`
	SeqNo     int64  `json:"seq_no" db:"seq_no"`

	EventID    string `json:"event_id" db:"event_id"`
	DeliveryID string `json:"delivery_id" db:"delivery_id"`

	PayloadEnc []byte            `json:"-" db:"payload_enc"`
	Headers    map[string]string `json:"headers" db:"headers_json"`
	ShardKey   string            `json:"shard_key" db:"shard_key"`

	VisibleAt     time.Time  `json:"visible_at" db:"visible_at"`
	LeaseID       *string    `json:"lease_id,omitempty" db:"lease_id"`
	LeaseDeadline *time.Time `json:"lease_deadline,omitempty" db:"lease_deadline"`

	Attempts      int        `json:"attempts" db:"attempts"`
	LastAttemptAt *time.Time `json:"last_attempt_at,omitempty" db:"last_attempt_at"`
	LastError     *string    `json:"last_error,omitempty" db:"last_error"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

// Agent represents an EdgeBridge agent
type Agent struct {
	ID          string `json:"id" db:"id"`
	TenantID    string `json:"tenant_id" db:"tenant_id"`
	Name        string `json:"name" db:"name"`
	Description string `json:"description" db:"description"`

	RegionsAllowed []string `json:"regions_allowed" db:"regions_allowed"`
	IPAllowlist    []string `json:"ip_allowlist" db:"ip_allowlist"`

	ClientCertPEM         string     `json:"-" db:"client_cert_pem"`
	ClientCertFingerprint string     `json:"client_cert_fingerprint" db:"client_cert_fingerprint"`
	CertExpiresAt         *time.Time `json:"cert_expires_at" db:"cert_expires_at"`

	Status   string     `json:"status" db:"status"`
	LastSeen *time.Time `json:"last_seen" db:"last_seen"`
	LastIP   string     `json:"last_ip,omitempty" db:"last_ip"`
	Version  string     `json:"version,omitempty" db:"version"`

	MaxInflight         int `json:"max_inflight" db:"max_inflight"`
	FetchTimeoutSeconds int `json:"fetch_timeout_seconds" db:"fetch_timeout_seconds"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
	UpdatedAt time.Time `json:"updated_at" db:"updated_at"`
}

// AgentToken represents an agent access token
type AgentToken struct {
	ID          string   `json:"id" db:"id"`
	AgentID     string   `json:"agent_id" db:"agent_id"`
	Name        string   `json:"name" db:"name"`
	TokenHash   []byte   `json:"-" db:"token_hash"`
	TokenPrefix string   `json:"token_prefix" db:"token_prefix"`
	InboxIDs    []string `json:"inbox_ids" db:"inbox_ids"`
	Scopes      []string `json:"scopes" db:"scopes"`

	ExpiresAt  *time.Time `json:"expires_at" db:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at" db:"last_used_at"`
	LastUsedIP string     `json:"last_used_ip,omitempty" db:"last_used_ip"`
	Status     string     `json:"status" db:"status"`

	CreatedAt time.Time `json:"created_at" db:"created_at"`
}

// LeaseRequest represents a message lease request
type LeaseRequest struct {
	InboxID     string
	Partition   int
	MaxMessages int
	LeaseTTL    time.Duration
	AgentID     string
}

// LeasedMessage represents a leased message
type LeasedMessage struct {
	Message
	LeaseID       string
	LeaseDeadline time.Time
}

// CreateInbox creates a new EdgeBridge inbox
func (s *Store) CreateInbox(ctx context.Context, inbox *Inbox) error {
	if inbox.ID == "" {
		inbox.ID = ulid.Make().String()
	}

	query := `
		INSERT INTO edge_inboxes (
			id, subscription_id, tenant_id, name, partitions, retention_days,
			max_inflight, encryption_enabled, kek_id, shard_key_path,
			max_message_size, status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING created_at, updated_at`

	err := s.db.QueryRow(ctx, query,
		inbox.ID, inbox.SubscriptionID, inbox.TenantID, inbox.Name,
		inbox.Partitions, inbox.RetentionDays, inbox.MaxInflight,
		inbox.EncryptionEnabled, nullString(inbox.KEKId), inbox.ShardKeyPath,
		inbox.MaxMessageSize, inbox.Status,
	).Scan(&inbox.CreatedAt, &inbox.UpdatedAt)

	if err != nil {
		return errors.Wrap(err, "failed to create inbox")
	}

	// Initialize partition offsets
	for i := 0; i < inbox.Partitions; i++ {
		_, err := s.db.Exec(ctx, `
			INSERT INTO edge_inbox_offsets (inbox_id, partition, last_seq, message_count)
			VALUES ($1, $2, 0, 0)`,
			inbox.ID, i)
		if err != nil {
			return errors.Wrapf(err, "failed to initialize partition %d", i)
		}
	}

	return nil
}

// AppendMessage adds a message to an inbox partition
func (s *Store) AppendMessage(ctx context.Context, inboxID string, eventID, deliveryID string, payload []byte, headers map[string]string, shardKey string) error {
	// Calculate partition from shard key
	partition := s.calculatePartition(shardKey, inboxID)

	// Get next sequence number for this partition
	seqNo, err := s.getNextSeqNo(ctx, inboxID, partition)
	if err != nil {
		return errors.Wrap(err, "failed to get next seq_no")
	}

	// Insert message
	query := `
		INSERT INTO edge_messages (
			inbox_id, partition, seq_no, event_id, delivery_id,
			payload_enc, headers_json, shard_key, visible_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())`

	_, err = s.db.Exec(ctx, query,
		inboxID, partition, seqNo, eventID, deliveryID,
		payload, headers, shardKey)

	if err != nil {
		return errors.Wrap(err, "failed to append message")
	}

	// Update offset tracking
	_, err = s.db.Exec(ctx, `SELECT advance_inbox_offset($1, $2, $3)`,
		inboxID, partition, seqNo)

	return errors.Wrap(err, "failed to advance offset")
}

// LeaseMessages leases available messages from an inbox partition
func (s *Store) LeaseMessages(ctx context.Context, req LeaseRequest) ([]LeasedMessage, error) {
	leaseID := generateLeaseID()
	leaseDeadline := time.Now().Add(req.LeaseTTL)

	// Lease messages with SKIP LOCKED for concurrency
	query := `
		UPDATE edge_messages 
		SET lease_id = $1, lease_deadline = $2
		WHERE id IN (
			SELECT id FROM edge_messages
			WHERE inbox_id = $3 
			  AND partition = $4
			  AND visible_at <= NOW()
			  AND lease_id IS NULL
			ORDER BY seq_no
			LIMIT $5
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, inbox_id, partition, seq_no, event_id, delivery_id,
		          payload_enc, headers_json, shard_key, visible_at,
		          attempts, created_at`

	rows, err := s.db.Query(ctx, query,
		leaseID, leaseDeadline, req.InboxID, req.Partition, req.MaxMessages)
	if err != nil {
		return nil, errors.Wrap(err, "failed to lease messages")
	}
	defer rows.Close()

	var messages []LeasedMessage
	for rows.Next() {
		var msg LeasedMessage
		err := rows.Scan(
			&msg.ID, &msg.InboxID, &msg.Partition, &msg.SeqNo,
			&msg.EventID, &msg.DeliveryID, &msg.PayloadEnc,
			&msg.Headers, &msg.ShardKey, &msg.VisibleAt,
			&msg.Attempts, &msg.CreatedAt,
		)
		if err != nil {
			return nil, errors.Wrap(err, "failed to scan message")
		}

		msg.LeaseID = leaseID
		msg.LeaseDeadline = leaseDeadline
		messages = append(messages, msg)
	}

	return messages, nil
}

// AckMessage acknowledges a leased message (deletes it)
func (s *Store) AckMessage(ctx context.Context, leaseID string, seqNo int64) error {
	query := `
		DELETE FROM edge_messages 
		WHERE lease_id = $1 AND seq_no = $2`

	result, err := s.db.Exec(ctx, query, leaseID, seqNo)
	if err != nil {
		return errors.Wrap(err, "failed to ack message")
	}

	rowsAffected := result.RowsAffected()
	if rowsAffected == 0 {
		return errors.New("message not found or lease expired")
	}

	return nil
}

// NackMessage negative acknowledges a message (requeue with backoff)
func (s *Store) NackMessage(ctx context.Context, leaseID string, seqNo int64, reason string, delaySeconds int) error {
	backoff := time.Duration(delaySeconds) * time.Second
	if delaySeconds == 0 {
		// Exponential backoff: 2^attempts seconds with jitter
		query := `SELECT attempts FROM edge_messages WHERE lease_id = $1 AND seq_no = $2`
		var attempts int
		err := s.db.QueryRow(ctx, query, leaseID, seqNo).Scan(&attempts)
		if err != nil {
			return errors.Wrap(err, "failed to get attempt count")
		}

		// Exponential backoff with max 1 hour
		backoffSecs := min(1<<attempts, 3600)
		jitter := time.Duration(float64(backoffSecs) * 0.1) // 10% jitter
		backoff = time.Duration(backoffSecs)*time.Second + jitter
	}

	query := `
		UPDATE edge_messages 
		SET lease_id = NULL,
		    lease_deadline = NULL,
		    visible_at = NOW() + $3::interval,
		    attempts = attempts + 1,
		    last_attempt_at = NOW(),
		    last_error = $4
		WHERE lease_id = $1 AND seq_no = $2`

	result, err := s.db.Exec(ctx, query, leaseID, seqNo, backoff, reason)
	if err != nil {
		return errors.Wrap(err, "failed to nack message")
	}

	if result.RowsAffected() == 0 {
		return errors.New("message not found or lease expired")
	}

	return nil
}

// ExtendLease extends the deadline for active leases
func (s *Store) ExtendLease(ctx context.Context, leaseIDs []string, extensionTTL time.Duration) error {
	if len(leaseIDs) == 0 {
		return nil
	}

	query := `
		UPDATE edge_messages 
		SET lease_deadline = lease_deadline + $1::interval
		WHERE lease_id = ANY($2) AND lease_deadline > NOW()`

	_, err := s.db.Exec(ctx, query, extensionTTL, leaseIDs)
	return errors.Wrap(err, "failed to extend leases")
}

// ExpireLeases releases expired leases back to available
func (s *Store) ExpireLeases(ctx context.Context) (int, error) {
	query := `
		UPDATE edge_messages 
		SET lease_id = NULL,
		    lease_deadline = NULL,
		    visible_at = NOW() + (attempts * interval '2 seconds'),
		    attempts = attempts + 1,
		    last_attempt_at = NOW(),
		    last_error = 'lease expired'
		WHERE lease_deadline < NOW() AND lease_id IS NOT NULL`

	result, err := s.db.Exec(ctx, query)
	if err != nil {
		return 0, errors.Wrap(err, "failed to expire leases")
	}

	return int(result.RowsAffected()), nil
}

// GetInboxDepth returns the depth (unacked message count) for an inbox
func (s *Store) GetInboxDepth(ctx context.Context, inboxID string) (map[int]int64, error) {
	query := `
		SELECT partition, COUNT(*) as depth
		FROM edge_messages 
		WHERE inbox_id = $1 AND lease_id IS NULL
		GROUP BY partition`

	rows, err := s.db.Query(ctx, query, inboxID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get inbox depth")
	}
	defer rows.Close()

	depths := make(map[int]int64)
	for rows.Next() {
		var partition int
		var depth int64
		if err := rows.Scan(&partition, &depth); err != nil {
			return nil, errors.Wrap(err, "failed to scan depth")
		}
		depths[partition] = depth
	}

	return depths, nil
}

// CreateAgent creates a new EdgeBridge agent
func (s *Store) CreateAgent(ctx context.Context, agent *Agent) error {
	if agent.ID == "" {
		agent.ID = ulid.Make().String()
	}

	query := `
		INSERT INTO edge_agents (
			id, tenant_id, name, description, regions_allowed, ip_allowlist,
			client_cert_pem, client_cert_fingerprint, cert_expires_at,
			status, max_inflight, fetch_timeout_seconds
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
		RETURNING created_at, updated_at`

	err := s.db.QueryRow(ctx, query,
		agent.ID, agent.TenantID, agent.Name, agent.Description,
		agent.RegionsAllowed, agent.IPAllowlist,
		nullString(agent.ClientCertPEM), nullString(agent.ClientCertFingerprint),
		nullTime(agent.CertExpiresAt), agent.Status,
		agent.MaxInflight, agent.FetchTimeoutSeconds,
	).Scan(&agent.CreatedAt, &agent.UpdatedAt)

	return errors.Wrap(err, "failed to create agent")
}

// CreateAgentToken creates a new token for an agent
func (s *Store) CreateAgentToken(ctx context.Context, agentID, name string, inboxIDs []string, scopes []string, expiresAt *time.Time) (*AgentToken, string, error) {
	// Generate secure token
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return nil, "", errors.Wrap(err, "failed to generate token")
	}

	token := hex.EncodeToString(tokenBytes)
	tokenPrefix := token[:8]

	// Hash token for storage
	tokenHash, err := hashToken(token)
	if err != nil {
		return nil, "", errors.Wrap(err, "failed to hash token")
	}

	agentToken := &AgentToken{
		ID:          ulid.Make().String(),
		AgentID:     agentID,
		Name:        name,
		TokenHash:   tokenHash,
		TokenPrefix: tokenPrefix,
		InboxIDs:    inboxIDs,
		Scopes:      scopes,
		ExpiresAt:   expiresAt,
		Status:      "active",
	}

	query := `
		INSERT INTO edge_agent_tokens (
			id, agent_id, name, token_hash, token_prefix,
			inbox_ids, scopes, expires_at, status
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		RETURNING created_at`

	err = s.db.QueryRow(ctx, query,
		agentToken.ID, agentToken.AgentID, agentToken.Name,
		agentToken.TokenHash, agentToken.TokenPrefix,
		agentToken.InboxIDs, agentToken.Scopes,
		nullTime(agentToken.ExpiresAt), agentToken.Status,
	).Scan(&agentToken.CreatedAt)

	if err != nil {
		return nil, "", errors.Wrap(err, "failed to create agent token")
	}

	return agentToken, token, nil
}

// ValidateAgentToken validates and returns agent info for a token
func (s *Store) ValidateAgentToken(ctx context.Context, token string) (*Agent, *AgentToken, error) {
	if len(token) < 8 {
		return nil, nil, errors.New("invalid token format")
	}

	tokenPrefix := token[:8]
	tokenHash, err := hashToken(token)
	if err != nil {
		return nil, nil, errors.Wrap(err, "failed to hash token")
	}

	query := `
		SELECT t.id, t.agent_id, t.name, t.inbox_ids, t.scopes,
		       t.expires_at, t.last_used_at, t.status, t.created_at,
		       a.id, a.tenant_id, a.name, a.status, a.last_seen,
		       a.version, a.max_inflight, a.fetch_timeout_seconds
		FROM edge_agent_tokens t
		JOIN edge_agents a ON t.agent_id = a.id
		WHERE t.token_prefix = $1 AND t.token_hash = $2 AND t.status = 'active'
		  AND (t.expires_at IS NULL OR t.expires_at > NOW())
		  AND a.status = 'active'`

	var agentToken AgentToken
	var agent Agent

	err = s.db.QueryRow(ctx, query, tokenPrefix, tokenHash).Scan(
		&agentToken.ID, &agentToken.AgentID, &agentToken.Name,
		&agentToken.InboxIDs, &agentToken.Scopes,
		&agentToken.ExpiresAt, &agentToken.LastUsedAt, &agentToken.Status, &agentToken.CreatedAt,
		&agent.ID, &agent.TenantID, &agent.Name, &agent.Status,
		&agent.LastSeen, &agent.Version, &agent.MaxInflight, &agent.FetchTimeoutSeconds,
	)

	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil, errors.New("invalid or expired token")
		}
		return nil, nil, errors.Wrap(err, "failed to validate token")
	}

	// Update last used
	_, err = s.db.Exec(ctx, `
		UPDATE edge_agent_tokens 
		SET last_used_at = NOW(), last_used_ip = $2
		WHERE id = $1`,
		agentToken.ID, "") // IP will be set by caller

	return &agent, &agentToken, nil
}

// UpdateAgentLastSeen updates agent last seen timestamp
func (s *Store) UpdateAgentLastSeen(ctx context.Context, agentID, version, ip string) error {
	query := `
		UPDATE edge_agents 
		SET last_seen = NOW(), version = $2, last_ip = $3
		WHERE id = $1`

	_, err := s.db.Exec(ctx, query, agentID, nullString(version), nullString(ip))
	return errors.Wrap(err, "failed to update agent last seen")
}

// Helper functions

func (s *Store) calculatePartition(shardKey, inboxID string) int {
	// Get partition count for this inbox
	var partitions int
	query := `SELECT partitions FROM edge_inboxes WHERE id = $1`
	s.db.QueryRow(context.Background(), query, inboxID).Scan(&partitions)

	if partitions == 0 {
		partitions = 32 // fallback
	}

	// Hash shard key to partition
	h := fnv.New32a()
	h.Write([]byte(shardKey))
	return int(h.Sum32()) % partitions
}

func (s *Store) getNextSeqNo(ctx context.Context, inboxID string, partition int) (int64, error) {
	query := `
		UPDATE edge_inbox_offsets 
		SET last_seq = last_seq + 1, updated_at = NOW()
		WHERE inbox_id = $1 AND partition = $2
		RETURNING last_seq`

	var seqNo int64
	err := s.db.QueryRow(ctx, query, inboxID, partition).Scan(&seqNo)
	if err != nil {
		return 0, errors.Wrap(err, "failed to get next seq_no")
	}

	return seqNo, nil
}

func generateLeaseID() string {
	return ulid.Make().String()
}

func nullString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullTime(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	return t
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
