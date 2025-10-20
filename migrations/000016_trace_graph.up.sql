-- TraceGraph data lineage and erasure orchestration schema
-- Field-level lineage tracking with privacy-preserving tokenization

-- Create partitioned lineage events table
CREATE TABLE lineage_events (
    id BIGSERIAL,
    tenant_id CHAR(26) NOT NULL,
    attempt_id BIGINT NOT NULL,
    event_id CHAR(26) NOT NULL,
    subscription_id CHAR(26) NOT NULL,
    endpoint_id CHAR(26) NOT NULL,
    vendor_id CHAR(26) NOT NULL,
    event_type TEXT NOT NULL,
    delivered_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    block_id BIGINT,
    receipt_ref JSONB,
    PRIMARY KEY (id, delivered_at)
) PARTITION BY RANGE (delivered_at);

-- Create monthly partitions for current year + 12 months
CREATE TABLE lineage_events_2024_12 PARTITION OF lineage_events 
    FOR VALUES FROM ('2024-12-01') TO ('2025-01-01');
CREATE TABLE lineage_events_2025_01 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-01-01') TO ('2025-02-01');
CREATE TABLE lineage_events_2025_02 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-02-01') TO ('2025-03-01');
CREATE TABLE lineage_events_2025_03 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-03-01') TO ('2025-04-01');
CREATE TABLE lineage_events_2025_04 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-04-01') TO ('2025-05-01');
CREATE TABLE lineage_events_2025_05 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-05-01') TO ('2025-06-01');
CREATE TABLE lineage_events_2025_06 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-06-01') TO ('2025-07-01');
CREATE TABLE lineage_events_2025_07 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-07-01') TO ('2025-08-01');
CREATE TABLE lineage_events_2025_08 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-08-01') TO ('2025-09-01');
CREATE TABLE lineage_events_2025_09 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-09-01') TO ('2025-10-01');
CREATE TABLE lineage_events_2025_10 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-10-01') TO ('2025-11-01');
CREATE TABLE lineage_events_2025_11 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-11-01') TO ('2025-12-01');
CREATE TABLE lineage_events_2025_12 PARTITION OF lineage_events 
    FOR VALUES FROM ('2025-12-01') TO ('2026-01-01');

-- Indexes on partitioned table
CREATE INDEX idx_lineage_tenant_delivered ON lineage_events(tenant_id, delivered_at DESC);
CREATE INDEX idx_lineage_event_id ON lineage_events(event_id);
CREATE INDEX idx_lineage_attempt ON lineage_events(attempt_id);
CREATE INDEX idx_lineage_subscription ON lineage_events(subscription_id);
CREATE INDEX idx_lineage_endpoint ON lineage_events(endpoint_id);
CREATE INDEX idx_lineage_vendor ON lineage_events(vendor_id);

-- Field-level lineage data
CREATE TABLE lineage_fields (
    id BIGSERIAL PRIMARY KEY,
    lineage_id BIGINT NOT NULL,
    path TEXT NOT NULL,
    tok_16 BYTEA NOT NULL,
    hash_32 BYTEA NOT NULL
);

-- Critical indexes for fast token lookups
CREATE INDEX idx_fields_tok_path ON lineage_fields(tok_16, path);
CREATE INDEX idx_fields_lineage ON lineage_fields(lineage_id);
CREATE INDEX idx_fields_path ON lineage_fields(path);

-- Identity index for blazing fast lookups
CREATE TABLE identity_index (
    tenant_id CHAR(26) NOT NULL,
    identity_kind TEXT NOT NULL,
    tok_16 BYTEA NOT NULL,
    first_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    seen_count BIGINT NOT NULL DEFAULT 1,
    PRIMARY KEY (tenant_id, identity_kind, tok_16)
);

-- Vendor catalog and endpoint mapping
CREATE TABLE vendor_catalog (
    vendor_id CHAR(26) PRIMARY KEY,
    name TEXT NOT NULL,
    erasure_api_kind TEXT NOT NULL DEFAULT 'http_template',
    auth_cfg JSONB NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE endpoint_vendor_map (
    endpoint_id CHAR(26) PRIMARY KEY,
    vendor_id CHAR(26) NOT NULL REFERENCES vendor_catalog(vendor_id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Erasure campaign orchestration
CREATE TABLE erasure_campaigns (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    identity_kind TEXT NOT NULL,
    identity_tok BYTEA NOT NULL,
    since TIMESTAMPTZ,
    until TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'running',
    requested_by TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ,
    
    CONSTRAINT chk_campaign_status CHECK (status IN ('running','completed','canceled','failed'))
);

CREATE INDEX idx_campaign_tenant_created ON erasure_campaigns(tenant_id, created_at DESC);
CREATE INDEX idx_campaign_status ON erasure_campaigns(status) WHERE status = 'running';
CREATE INDEX idx_campaign_identity ON erasure_campaigns(tenant_id, identity_kind, identity_tok);

-- Erasure tasks per vendor
CREATE TABLE erasure_tasks (
    id BIGSERIAL PRIMARY KEY,
    campaign_id CHAR(26) NOT NULL REFERENCES erasure_campaigns(id) ON DELETE CASCADE,
    vendor_id CHAR(26) NOT NULL REFERENCES vendor_catalog(vendor_id),
    status TEXT NOT NULL DEFAULT 'pending',
    attempt_count INT NOT NULL DEFAULT 0,
    last_error TEXT,
    receipt_ref JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    CONSTRAINT chk_task_status CHECK (status IN ('pending','inflight','completed','not_found','exception','canceled'))
);

CREATE INDEX idx_tasks_campaign ON erasure_tasks(campaign_id);
CREATE INDEX idx_tasks_vendor ON erasure_tasks(vendor_id);
CREATE INDEX idx_tasks_status ON erasure_tasks(status) WHERE status IN ('pending','inflight');
CREATE UNIQUE INDEX idx_tasks_campaign_vendor ON erasure_tasks(campaign_id, vendor_id);

-- Retention policies
CREATE TABLE trace_retention (
    tenant_id CHAR(26) NOT NULL,
    path TEXT NOT NULL,
    keep_days INT NOT NULL,
    action TEXT NOT NULL DEFAULT 'prune',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (tenant_id, path),
    CONSTRAINT chk_retention_action CHECK (action IN ('prune','mask','crypto_erase'))
);

-- Row Level Security for multi-tenancy
ALTER TABLE lineage_events ENABLE ROW LEVEL SECURITY;
ALTER TABLE lineage_fields ENABLE ROW LEVEL SECURITY;
ALTER TABLE identity_index ENABLE ROW LEVEL SECURITY;
ALTER TABLE erasure_campaigns ENABLE ROW LEVEL SECURITY;
ALTER TABLE trace_retention ENABLE ROW LEVEL SECURITY;

-- Trigger for updating timestamps
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_vendor_catalog_updated_at 
    BEFORE UPDATE ON vendor_catalog 
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_erasure_tasks_updated_at 
    BEFORE UPDATE ON erasure_tasks 
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- Function to upsert identity index
CREATE OR REPLACE FUNCTION upsert_identity_index(
    p_tenant_id CHAR(26),
    p_identity_kind TEXT,
    p_tok_16 BYTEA
) RETURNS VOID AS $$
BEGIN
    INSERT INTO identity_index (tenant_id, identity_kind, tok_16, first_seen, last_seen, seen_count)
    VALUES (p_tenant_id, p_identity_kind, p_tok_16, NOW(), NOW(), 1)
    ON CONFLICT (tenant_id, identity_kind, tok_16)
    DO UPDATE SET
        last_seen = NOW(),
        seen_count = identity_index.seen_count + 1;
END;
$$ language 'plpgsql';

-- Function for efficient lineage insertion with identity indexing
CREATE OR REPLACE FUNCTION insert_lineage_with_identity(
    p_tenant_id CHAR(26),
    p_attempt_id BIGINT,
    p_event_id CHAR(26),
    p_subscription_id CHAR(26),
    p_endpoint_id CHAR(26),
    p_vendor_id CHAR(26),
    p_event_type TEXT,
    p_delivered_at TIMESTAMPTZ,
    p_block_id BIGINT,
    p_receipt_ref JSONB,
    p_fields JSONB -- [{"path": "...", "tok_16": "base64", "hash_32": "base64"}]
) RETURNS BIGINT AS $$
DECLARE
    lineage_id BIGINT;
    field_rec RECORD;
BEGIN
    -- Insert lineage event
    INSERT INTO lineage_events (
        tenant_id, attempt_id, event_id, subscription_id, 
        endpoint_id, vendor_id, event_type, delivered_at, 
        block_id, receipt_ref
    ) VALUES (
        p_tenant_id, p_attempt_id, p_event_id, p_subscription_id,
        p_endpoint_id, p_vendor_id, p_event_type, p_delivered_at,
        p_block_id, p_receipt_ref
    ) RETURNING id INTO lineage_id;
    
    -- Insert fields and update identity index
    FOR field_rec IN SELECT * FROM jsonb_to_recordset(p_fields) AS x(path TEXT, tok_16 TEXT, hash_32 TEXT)
    LOOP
        -- Insert field record
        INSERT INTO lineage_fields (lineage_id, path, tok_16, hash_32)
        VALUES (lineage_id, field_rec.path, decode(field_rec.tok_16, 'base64'), decode(field_rec.hash_32, 'base64'));
        
        -- Update identity index if this looks like an identity field
        IF field_rec.path ~ '\.(email|user_id|id|customer_id|phone)$' THEN
            PERFORM upsert_identity_index(
                p_tenant_id,
                regexp_replace(field_rec.path, '.*\.', ''), -- extract field name as kind
                decode(field_rec.tok_16, 'base64')
            );
        END IF;
    END LOOP;
    
    RETURN lineage_id;
END;
$$ language 'plpgsql';

-- View for lineage with vendor info
CREATE VIEW lineage_with_vendors AS
SELECT 
    le.id,
    le.tenant_id,
    le.attempt_id,
    le.event_id,
    le.subscription_id,
    le.endpoint_id,
    le.vendor_id,
    vc.name as vendor_name,
    le.event_type,
    le.delivered_at,
    le.block_id,
    le.receipt_ref
FROM lineage_events le
JOIN vendor_catalog vc ON le.vendor_id = vc.vendor_id;

-- Materialized view for vendor field counts (refresh periodically)
CREATE MATERIALIZED VIEW vendor_field_stats AS
SELECT 
    le.tenant_id,
    le.vendor_id,
    vc.name as vendor_name,
    lf.path,
    COUNT(*) as field_count,
    COUNT(DISTINCT le.event_id) as event_count,
    MIN(le.delivered_at) as first_seen,
    MAX(le.delivered_at) as last_seen
FROM lineage_events le
JOIN lineage_fields lf ON le.id = lf.lineage_id
JOIN vendor_catalog vc ON le.vendor_id = vc.vendor_id
WHERE le.delivered_at >= NOW() - INTERVAL '90 days'
GROUP BY le.tenant_id, le.vendor_id, vc.name, lf.path;

CREATE UNIQUE INDEX idx_vendor_field_stats ON vendor_field_stats(tenant_id, vendor_id, path);

-- Comments
COMMENT ON TABLE lineage_events IS 'Partitioned table tracking successful webhook deliveries';
COMMENT ON TABLE lineage_fields IS 'Field-level lineage with privacy-preserving tokens';
COMMENT ON TABLE identity_index IS 'Fast lookup index for identity resolution';
COMMENT ON TABLE vendor_catalog IS 'Registry of downstream vendors and their erasure APIs';
COMMENT ON TABLE endpoint_vendor_map IS 'Mapping from webhook endpoints to vendors';
COMMENT ON TABLE erasure_campaigns IS 'Data deletion campaigns for GDPR/CCPA compliance';
COMMENT ON TABLE erasure_tasks IS 'Individual erasure tasks per vendor';
COMMENT ON TABLE trace_retention IS 'Field-level retention policies';

-- Grant permissions for application roles (assumes they exist)
-- GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA public TO trace_writer;
-- GRANT SELECT ON ALL TABLES IN SCHEMA public TO trace_reader;