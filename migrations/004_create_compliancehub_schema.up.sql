-- ComplianceHub Core Schema
-- Full compliance module for automated controls and audit-ready evidence

-- Compliance frameworks (SOC 2, ISO 27001, GDPR, etc)
CREATE TABLE frameworks (
    id CHAR(26) PRIMARY KEY,
    key TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Controls catalog with framework mappings
CREATE TABLE controls (
    id CHAR(26) PRIMARY KEY,
    key TEXT UNIQUE NOT NULL,
    title TEXT NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('automated','manual','hybrid')),
    description TEXT NOT NULL DEFAULT '',
    mapping JSONB NOT NULL DEFAULT '[]',
    policy JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Control execution status per tenant
CREATE TABLE control_status (
    id BIGSERIAL PRIMARY KEY,
    control_id CHAR(26) NOT NULL REFERENCES controls(id) ON DELETE CASCADE,
    tenant_id CHAR(26) NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pass','fail','warn','unknown')),
    severity TEXT NOT NULL CHECK (severity IN ('low','medium','high','critical')) DEFAULT 'low',
    last_run TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_due TIMESTAMPTZ,
    evidence_ids JSONB NOT NULL DEFAULT '[]',
    message TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Policy packs for enforcement
CREATE TABLE policies (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    pack_key TEXT NOT NULL,
    version INT NOT NULL DEFAULT 1,
    json JSONB NOT NULL,
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Compliance violations tracking
CREATE TABLE violations (
    id CHAR(26) PRIMARY KEY,
    control_id CHAR(26) NOT NULL REFERENCES controls(id) ON DELETE CASCADE,
    tenant_id CHAR(26) NOT NULL,
    detected_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    status TEXT NOT NULL CHECK (status IN ('open','in_progress','resolved','waived')) DEFAULT 'open',
    ticket_ref TEXT,
    details JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Evidence storage with WORM links
CREATE TABLE evidence (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    kind TEXT NOT NULL,
    source TEXT NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    hash_sha256 BYTEA NOT NULL,
    bytes INT NOT NULL,
    url TEXT NOT NULL,
    meta JSONB NOT NULL DEFAULT '{}',
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Generated audit packs
CREATE TABLE audit_packs (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    framework_key TEXT NOT NULL,
    period_start TIMESTAMPTZ NOT NULL,
    period_end TIMESTAMPTZ NOT NULL,
    url_zip TEXT NOT NULL,
    url_pdf TEXT NOT NULL,
    hash_sha256 BYTEA NOT NULL,
    anchored BOOLEAN NOT NULL DEFAULT FALSE,
    anchor_ref TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Vendor registry for privacy ops
CREATE TABLE vendors (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    name TEXT NOT NULL,
    dpa_url TEXT,
    regions JSONB NOT NULL DEFAULT '[]',
    purposes JSONB NOT NULL DEFAULT '[]',
    risk_level TEXT NOT NULL DEFAULT 'medium',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Data Protection Impact Assessments
CREATE TABLE dpia (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    vendor_id CHAR(26) NOT NULL REFERENCES vendors(id) ON DELETE CASCADE,
    assessment JSONB NOT NULL,
    approved_by TEXT,
    approved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Auditor access sessions
CREATE TABLE auditor_sessions (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    scope JSONB NOT NULL,
    token_hash BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_by TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Indexes for performance
CREATE INDEX idx_control_status_tenant ON control_status(tenant_id, last_run DESC);
CREATE INDEX idx_control_status_control ON control_status(control_id, status);
CREATE INDEX idx_policies_tenant ON policies(tenant_id, active);
CREATE INDEX idx_violations_tenant ON violations(tenant_id, status);
CREATE INDEX idx_violations_control ON violations(control_id, detected_at DESC);
CREATE INDEX idx_evidence_tenant ON evidence(tenant_id, captured_at DESC);
CREATE INDEX idx_evidence_kind ON evidence(kind, source);
CREATE INDEX idx_audit_packs_tenant ON audit_packs(tenant_id, framework_key);
CREATE INDEX idx_vendors_tenant ON vendors(tenant_id);
CREATE INDEX idx_dpia_vendor ON dpia(vendor_id);
CREATE INDEX idx_auditor_sessions_tenant ON auditor_sessions(tenant_id, expires_at);
CREATE INDEX idx_auditor_sessions_token ON auditor_sessions(token_hash);

-- Updated_at triggers
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_frameworks_updated_at BEFORE UPDATE ON frameworks
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_controls_updated_at BEFORE UPDATE ON controls
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_control_status_updated_at BEFORE UPDATE ON control_status
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_policies_updated_at BEFORE UPDATE ON policies
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_violations_updated_at BEFORE UPDATE ON violations
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_evidence_updated_at BEFORE UPDATE ON evidence
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_audit_packs_updated_at BEFORE UPDATE ON audit_packs
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_vendors_updated_at BEFORE UPDATE ON vendors
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_dpia_updated_at BEFORE UPDATE ON dpia
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_auditor_sessions_updated_at BEFORE UPDATE ON auditor_sessions
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();