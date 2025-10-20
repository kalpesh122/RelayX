package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	
	"github.com/RelayX/Backend/pkg/comp/types"
)

type Store struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

func (s *Store) DB() *pgxpool.Pool {
	return s.db
}

func (s *Store) GetFrameworks(ctx context.Context) ([]types.Framework, error) {
	query := `
		SELECT id, key, name, created_at, updated_at 
		FROM frameworks 
		ORDER BY key`
	
	rows, err := s.db.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var frameworks []types.Framework
	for rows.Next() {
		var f types.Framework
		err := rows.Scan(&f.ID, &f.Key, &f.Name, &f.CreatedAt, &f.UpdatedAt)
		if err != nil {
			return nil, err
		}
		frameworks = append(frameworks, f)
	}
	return frameworks, rows.Err()
}

func (s *Store) GetFramework(ctx context.Context, key string) (*types.Framework, error) {
	query := `
		SELECT id, key, name, created_at, updated_at 
		FROM frameworks 
		WHERE key = $1`
	
	var f types.Framework
	err := s.db.QueryRow(ctx, query, key).Scan(
		&f.ID, &f.Key, &f.Name, &f.CreatedAt, &f.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &f, nil
}

func (s *Store) GetControls(ctx context.Context, frameworkKey string) ([]types.Control, error) {
	var query string
	var args []interface{}
	
	if frameworkKey != "" {
		query = `
			SELECT id, key, title, kind, description, mapping, policy, created_at, updated_at
			FROM controls 
			WHERE mapping @> $1
			ORDER BY key`
		args = []interface{}{fmt.Sprintf(`[{"framework_key": "%s"}]`, frameworkKey)}
	} else {
		query = `
			SELECT id, key, title, kind, description, mapping, policy, created_at, updated_at
			FROM controls 
			ORDER BY key`
	}
	
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var controls []types.Control
	for rows.Next() {
		var c types.Control
		err := rows.Scan(&c.ID, &c.Key, &c.Title, &c.Kind, &c.Description, 
			&c.Mapping, &c.Policy, &c.CreatedAt, &c.UpdatedAt)
		if err != nil {
			return nil, err
		}
		controls = append(controls, c)
	}
	return controls, rows.Err()
}

func (s *Store) GetControl(ctx context.Context, controlKey string) (*types.Control, error) {
	query := `
		SELECT id, key, title, kind, description, mapping, policy, created_at, updated_at
		FROM controls 
		WHERE key = $1`
	
	var c types.Control
	err := s.db.QueryRow(ctx, query, controlKey).Scan(
		&c.ID, &c.Key, &c.Title, &c.Kind, &c.Description, 
		&c.Mapping, &c.Policy, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &c, nil
}

func (s *Store) GetControlStatus(ctx context.Context, tenantID, controlKey string) (*types.ControlStatus, error) {
	query := `
		SELECT cs.id, cs.control_id, cs.tenant_id, cs.status, cs.severity, 
		       cs.last_run, cs.next_due, cs.evidence_ids, cs.message, 
		       cs.created_at, cs.updated_at
		FROM control_status cs
		JOIN controls c ON c.id = cs.control_id
		WHERE c.key = $1 AND cs.tenant_id = $2
		ORDER BY cs.last_run DESC
		LIMIT 1`
	
	var cs types.ControlStatus
	err := s.db.QueryRow(ctx, query, controlKey, tenantID).Scan(
		&cs.ID, &cs.ControlID, &cs.TenantID, &cs.Status, &cs.Severity,
		&cs.LastRun, &cs.NextDue, &cs.EvidenceIDs, &cs.Message,
		&cs.CreatedAt, &cs.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &cs, nil
}

func (s *Store) CreateControlStatus(ctx context.Context, cs *types.ControlStatus) error {
	query := `
		INSERT INTO control_status (control_id, tenant_id, status, severity, 
		                          last_run, next_due, evidence_ids, message)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`
	
	_, err := s.db.Exec(ctx, query, cs.ControlID, cs.TenantID, cs.Status, 
		cs.Severity, cs.LastRun, cs.NextDue, cs.EvidenceIDs, cs.Message)
	return err
}

func (s *Store) UpdateControlStatus(ctx context.Context, cs *types.ControlStatus) error {
	query := `
		UPDATE control_status 
		SET status = $3, severity = $4, last_run = $5, next_due = $6, 
		    evidence_ids = $7, message = $8, updated_at = now()
		WHERE control_id = $1 AND tenant_id = $2`
	
	_, err := s.db.Exec(ctx, query, cs.ControlID, cs.TenantID, cs.Status,
		cs.Severity, cs.LastRun, cs.NextDue, cs.EvidenceIDs, cs.Message)
	return err
}

func (s *Store) GetPolicies(ctx context.Context, tenantID string, active *bool) ([]types.Policy, error) {
	var query string
	var args []interface{}
	
	if active != nil {
		query = `
			SELECT id, tenant_id, pack_key, version, json, active, created_at, updated_at
			FROM policies 
			WHERE tenant_id = $1 AND active = $2
			ORDER BY pack_key, version DESC`
		args = []interface{}{tenantID, *active}
	} else {
		query = `
			SELECT id, tenant_id, pack_key, version, json, active, created_at, updated_at
			FROM policies 
			WHERE tenant_id = $1
			ORDER BY pack_key, version DESC`
		args = []interface{}{tenantID}
	}
	
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var policies []types.Policy
	for rows.Next() {
		var p types.Policy
		err := rows.Scan(&p.ID, &p.TenantID, &p.PackKey, &p.Version, 
			&p.JSON, &p.Active, &p.CreatedAt, &p.UpdatedAt)
		if err != nil {
			return nil, err
		}
		policies = append(policies, p)
	}
	return policies, rows.Err()
}

func (s *Store) CreatePolicy(ctx context.Context, p *types.Policy) error {
	query := `
		INSERT INTO policies (id, tenant_id, pack_key, version, json, active)
		VALUES ($1, $2, $3, $4, $5, $6)`
	
	_, err := s.db.Exec(ctx, query, p.ID, p.TenantID, p.PackKey, 
		p.Version, p.JSON, p.Active)
	return err
}

func (s *Store) UpdatePolicy(ctx context.Context, p *types.Policy) error {
	query := `
		UPDATE policies 
		SET json = $3, active = $4, updated_at = now()
		WHERE id = $1 AND tenant_id = $2`
	
	_, err := s.db.Exec(ctx, query, p.ID, p.TenantID, p.JSON, p.Active)
	return err
}

func (s *Store) GetViolations(ctx context.Context, tenantID string, status string) ([]types.Violation, error) {
	var query string
	var args []interface{}
	
	if status != "" {
		query = `
			SELECT id, control_id, tenant_id, detected_at, status, ticket_ref, 
			       details, created_at, updated_at
			FROM violations 
			WHERE tenant_id = $1 AND status = $2
			ORDER BY detected_at DESC`
		args = []interface{}{tenantID, status}
	} else {
		query = `
			SELECT id, control_id, tenant_id, detected_at, status, ticket_ref, 
			       details, created_at, updated_at
			FROM violations 
			WHERE tenant_id = $1
			ORDER BY detected_at DESC`
		args = []interface{}{tenantID}
	}
	
	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var violations []types.Violation
	for rows.Next() {
		var v types.Violation
		err := rows.Scan(&v.ID, &v.ControlID, &v.TenantID, &v.DetectedAt,
			&v.Status, &v.TicketRef, &v.Details, &v.CreatedAt, &v.UpdatedAt)
		if err != nil {
			return nil, err
		}
		violations = append(violations, v)
	}
	return violations, rows.Err()
}

func (s *Store) CreateViolation(ctx context.Context, v *types.Violation) error {
	query := `
		INSERT INTO violations (id, control_id, tenant_id, detected_at, status, details)
		VALUES ($1, $2, $3, $4, $5, $6)`
	
	_, err := s.db.Exec(ctx, query, v.ID, v.ControlID, v.TenantID, 
		v.DetectedAt, v.Status, v.Details)
	return err
}

func (s *Store) CreateEvidence(ctx context.Context, e *types.Evidence) error {
	query := `
		INSERT INTO evidence (id, tenant_id, kind, source, captured_at, 
		                    hash_sha256, bytes, url, meta, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`
	
	_, err := s.db.Exec(ctx, query, e.ID, e.TenantID, e.Kind, e.Source,
		e.CapturedAt, e.HashSHA256, e.Bytes, e.URL, e.Meta, e.ExpiresAt)
	return err
}

func (s *Store) GetEvidence(ctx context.Context, evidenceID string) (*types.Evidence, error) {
	query := `
		SELECT id, tenant_id, kind, source, captured_at, hash_sha256, bytes,
		       url, meta, expires_at, created_at, updated_at
		FROM evidence 
		WHERE id = $1`
	
	var e types.Evidence
	err := s.db.QueryRow(ctx, query, evidenceID).Scan(
		&e.ID, &e.TenantID, &e.Kind, &e.Source, &e.CapturedAt,
		&e.HashSHA256, &e.Bytes, &e.URL, &e.Meta, &e.ExpiresAt,
		&e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &e, nil
}

func (s *Store) GetEvidenceByTenant(ctx context.Context, tenantID string, limit int) ([]types.Evidence, error) {
	query := `
		SELECT id, tenant_id, kind, source, captured_at, hash_sha256, bytes,
		       url, meta, expires_at, created_at, updated_at
		FROM evidence 
		WHERE tenant_id = $1
		ORDER BY captured_at DESC
		LIMIT $2`
	
	rows, err := s.db.Query(ctx, query, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var evidence []types.Evidence
	for rows.Next() {
		var e types.Evidence
		err := rows.Scan(&e.ID, &e.TenantID, &e.Kind, &e.Source, &e.CapturedAt,
			&e.HashSHA256, &e.Bytes, &e.URL, &e.Meta, &e.ExpiresAt,
			&e.CreatedAt, &e.UpdatedAt)
		if err != nil {
			return nil, err
		}
		evidence = append(evidence, e)
	}
	return evidence, rows.Err()
}

func (s *Store) CreateAuditPack(ctx context.Context, ap *types.AuditPack) error {
	query := `
		INSERT INTO audit_packs (id, tenant_id, framework_key, period_start, 
		                       period_end, url_zip, url_pdf, hash_sha256, 
		                       anchored, anchor_ref)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`
	
	_, err := s.db.Exec(ctx, query, ap.ID, ap.TenantID, ap.FrameworkKey,
		ap.PeriodStart, ap.PeriodEnd, ap.URLZIP, ap.URLPDF, ap.HashSHA256,
		ap.Anchored, ap.AnchorRef)
	return err
}

func (s *Store) GetAuditPack(ctx context.Context, packID string) (*types.AuditPack, error) {
	query := `
		SELECT id, tenant_id, framework_key, period_start, period_end,
		       url_zip, url_pdf, hash_sha256, anchored, anchor_ref,
		       created_at, updated_at
		FROM audit_packs 
		WHERE id = $1`
	
	var ap types.AuditPack
	err := s.db.QueryRow(ctx, query, packID).Scan(
		&ap.ID, &ap.TenantID, &ap.FrameworkKey, &ap.PeriodStart, &ap.PeriodEnd,
		&ap.URLZIP, &ap.URLPDF, &ap.HashSHA256, &ap.Anchored, &ap.AnchorRef,
		&ap.CreatedAt, &ap.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &ap, nil
}

func (s *Store) CreateAuditorSession(ctx context.Context, as *types.AuditorSession) error {
	query := `
		INSERT INTO auditor_sessions (id, tenant_id, scope, token_hash, 
		                            expires_at, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)`
	
	_, err := s.db.Exec(ctx, query, as.ID, as.TenantID, as.Scope, 
		as.TokenHash, as.ExpiresAt, as.CreatedBy)
	return err
}

func (s *Store) GetAuditorSession(ctx context.Context, tokenHash []byte) (*types.AuditorSession, error) {
	query := `
		SELECT id, tenant_id, scope, token_hash, expires_at, created_by,
		       created_at, updated_at
		FROM auditor_sessions 
		WHERE token_hash = $1 AND expires_at > now()`
	
	var as types.AuditorSession
	err := s.db.QueryRow(ctx, query, tokenHash).Scan(
		&as.ID, &as.TenantID, &as.Scope, &as.TokenHash, &as.ExpiresAt,
		&as.CreatedBy, &as.CreatedAt, &as.UpdatedAt)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return &as, nil
}

func (s *Store) DeleteAuditorSession(ctx context.Context, sessionID, tenantID string) error {
	query := `DELETE FROM auditor_sessions WHERE id = $1 AND tenant_id = $2`
	_, err := s.db.Exec(ctx, query, sessionID, tenantID)
	return err
}

func (s *Store) GetComplianceStatus(ctx context.Context, tenantID string) ([]types.ControlStatus, error) {
	query := `
		SELECT DISTINCT ON (cs.control_id) cs.id, cs.control_id, cs.tenant_id, 
		       cs.status, cs.severity, cs.last_run, cs.next_due, cs.evidence_ids, 
		       cs.message, cs.created_at, cs.updated_at
		FROM control_status cs
		WHERE cs.tenant_id = $1
		ORDER BY cs.control_id, cs.last_run DESC`
	
	rows, err := s.db.Query(ctx, query, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var statuses []types.ControlStatus
	for rows.Next() {
		var cs types.ControlStatus
		err := rows.Scan(&cs.ID, &cs.ControlID, &cs.TenantID, &cs.Status,
			&cs.Severity, &cs.LastRun, &cs.NextDue, &cs.EvidenceIDs,
			&cs.Message, &cs.CreatedAt, &cs.UpdatedAt)
		if err != nil {
			return nil, err
		}
		statuses = append(statuses, cs)
	}
	return statuses, rows.Err()
}

func (s *Store) GetExpiringEvidence(ctx context.Context, tenantID string, withinDays int) ([]types.Evidence, error) {
	query := `
		SELECT id, tenant_id, kind, source, captured_at, hash_sha256, bytes,
		       url, meta, expires_at, created_at, updated_at
		FROM evidence 
		WHERE tenant_id = $1 AND expires_at IS NOT NULL 
		      AND expires_at <= now() + interval '%d days'
		ORDER BY expires_at ASC`
	
	rows, err := s.db.Query(ctx, fmt.Sprintf(query, withinDays), tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	
	var evidence []types.Evidence
	for rows.Next() {
		var e types.Evidence
		err := rows.Scan(&e.ID, &e.TenantID, &e.Kind, &e.Source, &e.CapturedAt,
			&e.HashSHA256, &e.Bytes, &e.URL, &e.Meta, &e.ExpiresAt,
			&e.CreatedAt, &e.UpdatedAt)
		if err != nil {
			return nil, err
		}
		evidence = append(evidence, e)
	}
	return evidence, rows.Err()
}