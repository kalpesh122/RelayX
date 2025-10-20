-- TrustMesh Enterprise database schema
-- Proof-of-Delivery ledger, DLP policies, BYOK keys, quarantine, and audit

-- Proof-of-Delivery receipts table
CREATE TABLE pod_receipts (
    receipt_id TEXT PRIMARY KEY,
    delivery_id TEXT NOT NULL,
    tenant_id TEXT NOT NULL,
    endpoint_id TEXT NOT NULL,
    event_id TEXT NOT NULL,
    
    -- Merkle tree data (populated when sealed)
    block_hash TEXT,
    block_height BIGINT,
    merkle_root TEXT,
    inclusion_proof TEXT[],
    leaf_index INTEGER,
    
    -- Delivery attestation
    status TEXT NOT NULL, -- delivered, failed, quarantined
    response_code INTEGER,
    response_body TEXT,
    headers_json JSONB,
    attempts INTEGER NOT NULL DEFAULT 1,
    
    -- Compliance metadata
    region TEXT NOT NULL,
    classification TEXT, -- public, internal, confidential, restricted
    retention_until TIMESTAMPTZ,
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    sealed_at TIMESTAMPTZ -- when included in block
);

-- Indexes for PoD receipts
CREATE INDEX idx_pod_receipts_tenant_id ON pod_receipts(tenant_id);
CREATE INDEX idx_pod_receipts_delivery_id ON pod_receipts(delivery_id);
CREATE INDEX idx_pod_receipts_endpoint_id ON pod_receipts(endpoint_id);
CREATE INDEX idx_pod_receipts_sealed_at ON pod_receipts(sealed_at) WHERE sealed_at IS NULL;
CREATE INDEX idx_pod_receipts_created_at ON pod_receipts(created_at);
CREATE INDEX idx_pod_receipts_block ON pod_receipts(block_hash, block_height) WHERE block_hash IS NOT NULL;

-- Merkle blocks table
CREATE TABLE merkle_blocks (
    block_hash TEXT PRIMARY KEY,
    block_height BIGINT NOT NULL,
    previous_hash TEXT NOT NULL,
    merkle_root TEXT NOT NULL,
    receipt_count INTEGER NOT NULL,
    tenant_id TEXT NOT NULL,
    
    -- Block metadata
    timestamp TIMESTAMPTZ NOT NULL,
    sealed_by TEXT NOT NULL,
    signature TEXT, -- cryptographic signature
    nonce TEXT NOT NULL,
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for Merkle blocks
CREATE UNIQUE INDEX idx_merkle_blocks_height_tenant ON merkle_blocks(tenant_id, block_height);
CREATE INDEX idx_merkle_blocks_tenant_id ON merkle_blocks(tenant_id);
CREATE INDEX idx_merkle_blocks_timestamp ON merkle_blocks(timestamp);

-- DLP policies table
CREATE TABLE dlp_policies (
    policy_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT,
    
    -- Policy configuration
    enabled BOOLEAN NOT NULL DEFAULT true,
    priority INTEGER NOT NULL DEFAULT 0,
    conditions_json JSONB NOT NULL,
    actions_json JSONB NOT NULL,
    
    -- Scope
    endpoint_ids TEXT[], -- null means all endpoints
    event_types TEXT[], -- null means all event types
    regions TEXT[], -- null means all regions
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for DLP policies
CREATE INDEX idx_dlp_policies_tenant_id ON dlp_policies(tenant_id);
CREATE INDEX idx_dlp_policies_enabled ON dlp_policies(enabled) WHERE enabled = true;
CREATE INDEX idx_dlp_policies_priority ON dlp_policies(priority DESC);
CREATE INDEX idx_dlp_policies_endpoint_ids ON dlp_policies USING GIN(endpoint_ids);
CREATE INDEX idx_dlp_policies_event_types ON dlp_policies USING GIN(event_types);
CREATE INDEX idx_dlp_policies_regions ON dlp_policies USING GIN(regions);

-- BYOK (Bring Your Own Key) keys table
CREATE TABLE byok_keys (
    key_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT,
    
    -- Key management
    kms_provider TEXT NOT NULL, -- aws-kms, gcp-kms, azure-kv, hashicorp-vault
    kms_key_id TEXT NOT NULL,
    kms_region TEXT,
    credentials_enc BYTEA, -- encrypted KMS credentials
    
    -- Key metadata
    key_version INTEGER NOT NULL DEFAULT 1,
    algorithm TEXT NOT NULL DEFAULT 'AES-256-GCM',
    key_size INTEGER NOT NULL DEFAULT 256,
    rotation_days INTEGER NOT NULL DEFAULT 90,
    
    status TEXT NOT NULL DEFAULT 'active', -- active, rotating, revoked
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for BYOK keys
CREATE INDEX idx_byok_keys_tenant_id ON byok_keys(tenant_id);
CREATE INDEX idx_byok_keys_status ON byok_keys(status);
CREATE INDEX idx_byok_keys_expires_at ON byok_keys(expires_at) WHERE expires_at IS NOT NULL;

-- Residency policies table
CREATE TABLE residency_policies (
    policy_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    
    -- Regional constraints
    allowed_regions TEXT[] NOT NULL,
    blocked_regions TEXT[],
    default_region TEXT NOT NULL,
    
    -- Routing rules
    endpoint_ids TEXT[], -- null means all endpoints
    event_types TEXT[], -- null means all event types
    pin_to_region BOOLEAN NOT NULL DEFAULT false,
    
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for residency policies
CREATE INDEX idx_residency_policies_tenant_id ON residency_policies(tenant_id);
CREATE INDEX idx_residency_policies_enabled ON residency_policies(enabled) WHERE enabled = true;
CREATE INDEX idx_residency_policies_endpoint_ids ON residency_policies USING GIN(endpoint_ids);
CREATE INDEX idx_residency_policies_event_types ON residency_policies USING GIN(event_types);

-- Quarantined deliveries table
CREATE TABLE quarantined_deliveries (
    delivery_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    endpoint_id TEXT NOT NULL,
    event_id TEXT NOT NULL,
    
    -- Quarantine reason
    reason TEXT NOT NULL,
    policy_id TEXT NOT NULL,
    violations_json TEXT[] NOT NULL,
    
    -- Original data (encrypted)
    payload_enc BYTEA NOT NULL,
    headers_json JSONB,
    metadata_json JSONB,
    
    -- Review workflow
    status TEXT NOT NULL DEFAULT 'pending', -- pending, approved, rejected, expired
    reviewed_by TEXT,
    reviewed_at TIMESTAMPTZ,
    review_notes TEXT,
    
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for quarantined deliveries
CREATE INDEX idx_quarantined_deliveries_tenant_id ON quarantined_deliveries(tenant_id);
CREATE INDEX idx_quarantined_deliveries_status ON quarantined_deliveries(status);
CREATE INDEX idx_quarantined_deliveries_expires_at ON quarantined_deliveries(expires_at);
CREATE INDEX idx_quarantined_deliveries_policy_id ON quarantined_deliveries(policy_id);
CREATE INDEX idx_quarantined_deliveries_created_at ON quarantined_deliveries(created_at);

-- Egress control rules table
CREATE TABLE egress_control_rules (
    rule_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT,
    
    -- Rule matching
    endpoint_ids TEXT[], -- null means all endpoints
    destinations TEXT[], -- domain patterns
    ip_allowlist INET[],
    ip_blocklist INET[],
    
    -- mTLS requirements
    require_mtls BOOLEAN NOT NULL DEFAULT false,
    client_cert_pem TEXT,
    client_key_pem TEXT, -- encrypted
    ca_cert_pem TEXT,
    
    -- Action
    action TEXT NOT NULL DEFAULT 'allow', -- allow, deny, inspect
    priority INTEGER NOT NULL DEFAULT 0,
    
    enabled BOOLEAN NOT NULL DEFAULT true,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for egress control rules
CREATE INDEX idx_egress_control_rules_tenant_id ON egress_control_rules(tenant_id);
CREATE INDEX idx_egress_control_rules_enabled ON egress_control_rules(enabled) WHERE enabled = true;
CREATE INDEX idx_egress_control_rules_priority ON egress_control_rules(priority DESC);
CREATE INDEX idx_egress_control_rules_endpoint_ids ON egress_control_rules USING GIN(endpoint_ids);
CREATE INDEX idx_egress_control_rules_ip_allowlist ON egress_control_rules USING GIN(ip_allowlist);
CREATE INDEX idx_egress_control_rules_ip_blocklist ON egress_control_rules USING GIN(ip_blocklist);

-- Audit log table
CREATE TABLE audit_log (
    entry_id TEXT PRIMARY KEY,
    tenant_id TEXT NOT NULL,
    user_id TEXT,
    
    -- Event details
    event_type TEXT NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id TEXT NOT NULL,
    action TEXT NOT NULL,
    
    -- Context
    metadata_json JSONB,
    ip_address INET,
    user_agent TEXT,
    source TEXT NOT NULL,
    
    -- Outcome
    status TEXT NOT NULL, -- success, failure, error
    error_message TEXT,
    
    timestamp TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for audit log
CREATE INDEX idx_audit_log_tenant_id ON audit_log(tenant_id);
CREATE INDEX idx_audit_log_timestamp ON audit_log(timestamp);
CREATE INDEX idx_audit_log_event_type ON audit_log(event_type);
CREATE INDEX idx_audit_log_resource_type ON audit_log(resource_type);
CREATE INDEX idx_audit_log_user_id ON audit_log(user_id) WHERE user_id IS NOT NULL;
CREATE INDEX idx_audit_log_status ON audit_log(status);

-- Partitioning for audit log by month (for large scale)
-- This would be implemented in production for better performance
-- CREATE TABLE audit_log_y2024m01 PARTITION OF audit_log 
-- FOR VALUES FROM ('2024-01-01') TO ('2024-02-01');

-- Row Level Security (RLS) policies
-- Enable RLS on tenant-specific tables
ALTER TABLE pod_receipts ENABLE ROW LEVEL SECURITY;
ALTER TABLE merkle_blocks ENABLE ROW LEVEL SECURITY;
ALTER TABLE dlp_policies ENABLE ROW LEVEL SECURITY;
ALTER TABLE byok_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE residency_policies ENABLE ROW LEVEL SECURITY;
ALTER TABLE quarantined_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE egress_control_rules ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;

-- RLS policies (would be created per tenant)
-- Example: CREATE POLICY tenant_isolation ON pod_receipts FOR ALL USING (tenant_id = current_setting('app.tenant_id'));

-- Triggers for updated_at timestamps
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_dlp_policies_updated_at BEFORE UPDATE ON dlp_policies FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_byok_keys_updated_at BEFORE UPDATE ON byok_keys FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_residency_policies_updated_at BEFORE UPDATE ON residency_policies FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_egress_control_rules_updated_at BEFORE UPDATE ON egress_control_rules FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- Views for common queries

-- View for pending receipts to be sealed
CREATE VIEW pending_receipts AS
SELECT * FROM pod_receipts 
WHERE sealed_at IS NULL 
AND created_at < NOW() - INTERVAL '10 seconds';

-- View for expired quarantine items
CREATE VIEW expired_quarantine AS
SELECT * FROM quarantined_deliveries 
WHERE expires_at < NOW() 
AND status = 'pending';

-- View for active policies by tenant
CREATE VIEW active_dlp_policies AS
SELECT * FROM dlp_policies 
WHERE enabled = true 
ORDER BY priority DESC;

-- Grant permissions (would be customized per deployment)
-- GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA public TO trustmesh_app;
-- GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO trustmesh_app;

-- Comments for documentation
COMMENT ON TABLE pod_receipts IS 'Proof-of-Delivery receipts for verifiable delivery attestation';
COMMENT ON TABLE merkle_blocks IS 'Merkle tree blocks containing sealed delivery receipts';
COMMENT ON TABLE dlp_policies IS 'Data Loss Prevention policies for content inspection';
COMMENT ON TABLE byok_keys IS 'Bring Your Own Key configurations for envelope encryption';
COMMENT ON TABLE residency_policies IS 'Data residency policies for regional compliance';
COMMENT ON TABLE quarantined_deliveries IS 'Deliveries quarantined for compliance review';
COMMENT ON TABLE egress_control_rules IS 'Outbound traffic control rules with mTLS support';
COMMENT ON TABLE audit_log IS 'Comprehensive audit trail for compliance and security';

-- Statistics for query optimization
ALTER TABLE pod_receipts SET (fillfactor = 90);
ALTER TABLE merkle_blocks SET (fillfactor = 95);
ALTER TABLE audit_log SET (fillfactor = 80); -- More inserts than updates