-- EdgeBridge Schema: Durable inboxes for pull-based delivery

-- EdgeBridge inboxes (one per edgebridge-enabled subscription)
CREATE TABLE edge_inboxes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    subscription_id UUID NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    partitions INTEGER NOT NULL DEFAULT 32,
    retention_days INTEGER NOT NULL DEFAULT 7,
    max_inflight INTEGER NOT NULL DEFAULT 1000,
    
    -- BYOK encryption settings
    encryption_enabled BOOLEAN NOT NULL DEFAULT false,
    kek_id UUID REFERENCES tenant_keys(id),
    
    -- Configuration
    shard_key_path TEXT NOT NULL DEFAULT '$.id', -- JSONPath for sharding
    max_message_size INTEGER NOT NULL DEFAULT 1048576, -- 1MB
    
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'draining')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    UNIQUE(subscription_id) -- one inbox per subscription
);

-- Partition offset tracking (maintains next seq_no per partition)
CREATE TABLE edge_inbox_offsets (
    inbox_id UUID NOT NULL REFERENCES edge_inboxes(id) ON DELETE CASCADE,
    partition INTEGER NOT NULL,
    last_seq BIGINT NOT NULL DEFAULT 0,
    message_count BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (inbox_id, partition)
);

-- Durable message storage (partitioned by shard key)
CREATE TABLE edge_messages (
    id BIGSERIAL PRIMARY KEY,
    inbox_id UUID NOT NULL REFERENCES edge_inboxes(id) ON DELETE CASCADE,
    partition INTEGER NOT NULL,
    seq_no BIGINT NOT NULL,
    
    -- Event reference
    event_id UUID NOT NULL REFERENCES events(id),
    delivery_id UUID NOT NULL REFERENCES deliveries(id),
    
    -- Message content (encrypted if BYOK enabled)
    payload_enc BYTEA NOT NULL,
    headers_json JSONB NOT NULL DEFAULT '{}',
    shard_key TEXT NOT NULL,
    
    -- Lease and visibility
    visible_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_id UUID,
    lease_deadline TIMESTAMPTZ,
    
    -- Retry tracking
    attempts INTEGER NOT NULL DEFAULT 0,
    last_attempt_at TIMESTAMPTZ,
    last_error TEXT,
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    -- Ensure seq_no uniqueness per inbox/partition
    UNIQUE(inbox_id, partition, seq_no),
    
    -- Composite indexes for efficient querying
    INDEX idx_edge_messages_lease (inbox_id, partition, visible_at, seq_no) WHERE lease_id IS NULL,
    INDEX idx_edge_messages_expired_leases (lease_deadline) WHERE lease_id IS NOT NULL,
    INDEX idx_edge_messages_cleanup (created_at, inbox_id) -- for retention cleanup
);

-- EdgeBridge agents (on-prem components)
CREATE TABLE edge_agents (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    description TEXT,
    
    -- Network and region constraints
    regions_allowed TEXT[] NOT NULL DEFAULT '{}',
    ip_allowlist CIDR[] NOT NULL DEFAULT '{}',
    
    -- mTLS configuration
    client_cert_pem TEXT, -- stored client certificate
    client_cert_fingerprint TEXT,
    cert_expires_at TIMESTAMPTZ,
    
    -- Runtime state
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'revoked')),
    last_seen TIMESTAMPTZ,
    last_ip INET,
    version TEXT,
    
    -- Performance settings
    max_inflight INTEGER NOT NULL DEFAULT 100,
    fetch_timeout_seconds INTEGER NOT NULL DEFAULT 30,
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    UNIQUE(tenant_id, name) -- unique agent names per tenant
);

-- Agent access tokens (secure, scoped, rotatable)
CREATE TABLE edge_agent_tokens (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    agent_id UUID NOT NULL REFERENCES edge_agents(id) ON DELETE CASCADE,
    name TEXT NOT NULL DEFAULT 'default',
    
    -- Token security
    token_hash BYTEA NOT NULL, -- bcrypt hash of token
    token_prefix TEXT NOT NULL, -- for identification (first 8 chars)
    
    -- Access control
    inbox_ids UUID[] NOT NULL DEFAULT '{}', -- scoped inbox access
    scopes TEXT[] NOT NULL DEFAULT '{"fetch", "ack"}',
    
    -- Lifecycle
    expires_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    last_used_ip INET,
    
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'revoked')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    UNIQUE(token_prefix)
);

-- Agent inbox subscriptions (which inboxes an agent can access)
CREATE TABLE edge_agent_inboxes (
    agent_id UUID NOT NULL REFERENCES edge_agents(id) ON DELETE CASCADE,
    inbox_id UUID NOT NULL REFERENCES edge_inboxes(id) ON DELETE CASCADE,
    partitions INTEGER[] NOT NULL DEFAULT '{}', -- specific partitions, empty = all
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    
    PRIMARY KEY (agent_id, inbox_id)
);

-- Delivery attempt tracking for EdgeBridge
CREATE TABLE edge_delivery_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    message_id BIGINT NOT NULL REFERENCES edge_messages(id) ON DELETE CASCADE,
    agent_id UUID NOT NULL REFERENCES edge_agents(id),
    
    -- Attempt details
    attempt_number INTEGER NOT NULL,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ,
    
    -- Result
    status TEXT NOT NULL CHECK (status IN ('pending', 'success', 'failed', 'timeout')),
    http_status INTEGER,
    response_body TEXT,
    error_message TEXT,
    
    -- Timing
    duration_ms INTEGER,
    
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Trigger to update updated_at timestamps
CREATE OR REPLACE FUNCTION update_updated_at_column()
RETURNS TRIGGER AS $$
BEGIN
    NEW.updated_at = NOW();
    RETURN NEW;
END;
$$ language 'plpgsql';

CREATE TRIGGER update_edge_inboxes_updated_at BEFORE UPDATE ON edge_inboxes 
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

CREATE TRIGGER update_edge_agents_updated_at BEFORE UPDATE ON edge_agents 
    FOR EACH ROW EXECUTE FUNCTION update_updated_at_column();

-- Function to advance partition offsets
CREATE OR REPLACE FUNCTION advance_inbox_offset(
    p_inbox_id UUID,
    p_partition INTEGER,
    p_seq_no BIGINT
) RETURNS VOID AS $$
BEGIN
    INSERT INTO edge_inbox_offsets (inbox_id, partition, last_seq, message_count, updated_at)
    VALUES (p_inbox_id, p_partition, p_seq_no, 1, NOW())
    ON CONFLICT (inbox_id, partition) 
    DO UPDATE SET 
        last_seq = GREATEST(edge_inbox_offsets.last_seq, p_seq_no),
        message_count = edge_inbox_offsets.message_count + 1,
        updated_at = NOW();
END;
$$ LANGUAGE plpgsql;

-- Function to cleanup expired messages
CREATE OR REPLACE FUNCTION cleanup_expired_edge_messages(
    p_retention_days INTEGER DEFAULT 7
) RETURNS INTEGER AS $$
DECLARE
    deleted_count INTEGER;
BEGIN
    DELETE FROM edge_messages 
    WHERE created_at < NOW() - INTERVAL '1 day' * p_retention_days;
    
    GET DIAGNOSTICS deleted_count = ROW_COUNT;
    RETURN deleted_count;
END;
$$ LANGUAGE plpgsql;

-- Initial indexes for optimal performance
CREATE INDEX CONCURRENTLY idx_edge_messages_tenant_partition ON edge_messages(inbox_id, partition, visible_at, seq_no);
CREATE INDEX CONCURRENTLY idx_edge_messages_lease_expiry ON edge_messages(lease_deadline) WHERE lease_id IS NOT NULL;
CREATE INDEX CONCURRENTLY idx_edge_agents_tenant ON edge_agents(tenant_id, status);
CREATE INDEX CONCURRENTLY idx_edge_agent_tokens_prefix ON edge_agent_tokens(token_prefix) WHERE status = 'active';

-- Views for monitoring and analytics
CREATE VIEW edge_inbox_stats AS
SELECT 
    i.id as inbox_id,
    i.name as inbox_name,
    i.tenant_id,
    COUNT(m.id) as total_messages,
    COUNT(m.id) FILTER (WHERE m.lease_id IS NULL) as available_messages,
    COUNT(m.id) FILTER (WHERE m.lease_id IS NOT NULL) as leased_messages,
    MAX(m.seq_no) as max_seq_no,
    MIN(m.visible_at) as oldest_message_at,
    AVG(m.attempts) as avg_attempts
FROM edge_inboxes i
LEFT JOIN edge_messages m ON i.id = m.inbox_id
GROUP BY i.id, i.name, i.tenant_id;

CREATE VIEW edge_agent_health AS
SELECT 
    a.id as agent_id,
    a.name as agent_name,
    a.tenant_id,
    a.status,
    a.last_seen,
    a.version,
    EXTRACT(EPOCH FROM (NOW() - a.last_seen)) as seconds_since_seen,
    COUNT(ai.inbox_id) as subscribed_inboxes,
    COUNT(t.id) FILTER (WHERE t.status = 'active') as active_tokens
FROM edge_agents a
LEFT JOIN edge_agent_inboxes ai ON a.id = ai.agent_id
LEFT JOIN edge_agent_tokens t ON a.id = t.agent_id
GROUP BY a.id, a.name, a.tenant_id, a.status, a.last_seen, a.version;