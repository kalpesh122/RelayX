-- ContractGuard schema governance database schema
-- Schemas, versions, consumer contracts, policies, canaries, and simulations

-- Schema registry table
CREATE TABLE schemas (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    type TEXT NOT NULL,                 -- e.g., 'order.created'
    format TEXT NOT NULL DEFAULT 'jsonschema',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX uq_schema_tenant_type ON schemas(tenant_id, type);
CREATE INDEX idx_schemas_tenant_id ON schemas(tenant_id);

-- Schema versions table
CREATE TABLE schema_versions (
    id CHAR(26) PRIMARY KEY,
    schema_id CHAR(26) NOT NULL REFERENCES schemas(id) ON DELETE CASCADE,
    version INT NOT NULL,
    json JSONB NOT NULL,
    compatibility TEXT NOT NULL CHECK (compatibility IN ('backward','forward','full','none')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX uq_schema_version ON schema_versions(schema_id, version);
CREATE INDEX idx_schema_versions_schema_id ON schema_versions(schema_id);

-- Version transformation maps
CREATE TABLE version_maps (
    id CHAR(26) PRIMARY KEY,
    from_version INT NOT NULL,
    to_version INT NOT NULL,
    schema_id CHAR(26) NOT NULL REFERENCES schemas(id) ON DELETE CASCADE,
    map_json JSONB NOT NULL,           -- {rename:{from:to}, defaults:{path:value}, coerce:{path:type}}
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX uq_map_from_to ON version_maps(schema_id, from_version, to_version);
CREATE INDEX idx_version_maps_schema_id ON version_maps(schema_id);

-- Consumer contracts
CREATE TABLE consumer_contracts (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    subscription_id CHAR(26) NOT NULL,
    schema_id CHAR(26) NOT NULL REFERENCES schemas(id) ON DELETE CASCADE,
    accept_min INT NOT NULL,
    accept_max INT NOT NULL,
    constraints JSONB NOT NULL DEFAULT '{}',  -- {required:[...], max_bytes:int, enums:{path:[...]}}
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE UNIQUE INDEX uq_consumer_sub ON consumer_contracts(subscription_id);
CREATE INDEX idx_consumer_contracts_tenant ON consumer_contracts(tenant_id);
CREATE INDEX idx_consumer_contracts_schema ON consumer_contracts(schema_id);

-- Contract policies per subscription
CREATE TABLE contract_policies (
    subscription_id CHAR(26) PRIMARY KEY,
    mode TEXT NOT NULL CHECK (mode IN ('enforce','autofix','warn','shadow')),
    active_schema_version INT NOT NULL,
    map_id CHAR(26) REFERENCES version_maps(id),                     -- optional map for autofix
    shadow_endpoint TEXT,                -- URL when mode=shadow
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_contract_policies_map ON contract_policies(map_id) WHERE map_id IS NOT NULL;

-- Canary rollouts
CREATE TABLE canaries (
    id CHAR(26) PRIMARY KEY,
    subscription_id CHAR(26) NOT NULL,
    target_version INT NOT NULL,             -- schema version we roll to
    steps JSONB NOT NULL,                    -- [{pct:int, duration_s:int}]
    step_index INT NOT NULL DEFAULT 0,
    status TEXT NOT NULL CHECK (status IN ('running','completed','rolled_back','paused')) DEFAULT 'running',
    thresholds JSONB NOT NULL DEFAULT '{"max_error_pct":0.5}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_canaries_subscription ON canaries(subscription_id);
CREATE INDEX idx_canaries_status ON canaries(status) WHERE status = 'running';

-- Simulation jobs
CREATE TABLE sim_jobs (
    id CHAR(26) PRIMARY KEY,
    tenant_id CHAR(26) NOT NULL,
    schema_id CHAR(26) NOT NULL REFERENCES schemas(id) ON DELETE CASCADE,
    version INT NOT NULL,
    since TIMESTAMPTZ,
    until TIMESTAMPTZ,
    sample_rate REAL NOT NULL DEFAULT 1.0,
    status TEXT NOT NULL CHECK (status IN ('running','completed','failed')) DEFAULT 'running',
    report JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_sim_jobs_tenant ON sim_jobs(tenant_id);
CREATE INDEX idx_sim_jobs_schema ON sim_jobs(schema_id);
CREATE INDEX idx_sim_jobs_status ON sim_jobs(status);

-- Contract metrics rollups (simple table for quick queries)
CREATE TABLE contract_metrics (
    id BIGSERIAL PRIMARY KEY,
    subscription_id CHAR(26) NOT NULL,
    ts TIMESTAMPTZ NOT NULL,
    total INT NOT NULL,
    ok INT NOT NULL,
    autofixed INT NOT NULL,
    warned INT NOT NULL,
    blocked INT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_contract_metrics_sub_ts ON contract_metrics(subscription_id, ts DESC);

-- Shadow delivery queue (Redis fallback)
CREATE TABLE shadow_queue (
    id BIGSERIAL PRIMARY KEY,
    subscription_id CHAR(26) NOT NULL,
    endpoint_url TEXT NOT NULL,
    headers JSONB NOT NULL,
    payload JSONB NOT NULL,
    schema_version INT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending','processing','completed','failed')) DEFAULT 'pending',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    processed_at TIMESTAMPTZ
);
CREATE INDEX idx_shadow_queue_status ON shadow_queue(status, created_at) WHERE status = 'pending';
CREATE INDEX idx_shadow_queue_subscription ON shadow_queue(subscription_id);

-- Row Level Security for multi-tenancy
ALTER TABLE schemas ENABLE ROW LEVEL SECURITY;
ALTER TABLE schema_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE version_maps ENABLE ROW LEVEL SECURITY;
ALTER TABLE consumer_contracts ENABLE ROW LEVEL SECURITY;
ALTER TABLE sim_jobs ENABLE ROW LEVEL SECURITY;
ALTER TABLE contract_metrics ENABLE ROW LEVEL SECURITY;

-- Triggers for updated_at timestamps
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_contract_policies_updated_at BEFORE UPDATE ON contract_policies FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_canaries_updated_at BEFORE UPDATE ON canaries FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();
CREATE TRIGGER update_sim_jobs_updated_at BEFORE UPDATE ON sim_jobs FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- Functions for common queries
CREATE OR REPLACE FUNCTION get_active_schema_version(sub_id CHAR(26))
RETURNS TABLE(schema_type TEXT, version INT, json_schema JSONB) AS $$
BEGIN
    RETURN QUERY
    SELECT s.type, cp.active_schema_version, sv.json
    FROM contract_policies cp
    JOIN consumer_contracts cc ON cc.subscription_id = cp.subscription_id
    JOIN schemas s ON s.id = cc.schema_id
    JOIN schema_versions sv ON sv.schema_id = s.id AND sv.version = cp.active_schema_version
    WHERE cp.subscription_id = sub_id;
END;
$$ LANGUAGE plpgsql;

-- Views for common queries
CREATE VIEW active_contracts AS
SELECT 
    cp.subscription_id,
    s.tenant_id,
    s.type as schema_type,
    cp.mode,
    cp.active_schema_version,
    cc.accept_min,
    cc.accept_max,
    cc.constraints,
    cp.shadow_endpoint,
    cp.map_id
FROM contract_policies cp
JOIN consumer_contracts cc ON cc.subscription_id = cp.subscription_id
JOIN schemas s ON s.id = cc.schema_id;

CREATE VIEW running_canaries AS
SELECT *
FROM canaries
WHERE status = 'running';

-- Comments for documentation
COMMENT ON TABLE schemas IS 'Schema registry for event types';
COMMENT ON TABLE schema_versions IS 'Versioned JSON schemas with compatibility modes';
COMMENT ON TABLE version_maps IS 'Transformation maps between schema versions';
COMMENT ON TABLE consumer_contracts IS 'Consumer acceptance ranges and constraints';
COMMENT ON TABLE contract_policies IS 'Per-subscription validation policies';
COMMENT ON TABLE canaries IS 'Gradual rollout configurations and state';
COMMENT ON TABLE sim_jobs IS 'Schema validation simulation jobs';
COMMENT ON TABLE contract_metrics IS 'Validation metrics rollups';
COMMENT ON TABLE shadow_queue IS 'Queue for shadow endpoint duplications';

-- Statistics for query optimization
ALTER TABLE schema_versions SET (fillfactor = 90);
ALTER TABLE contract_metrics SET (fillfactor = 80);
ALTER TABLE shadow_queue SET (fillfactor = 80);