-- Enable extensions
CREATE EXTENSION IF NOT EXISTS "pgcrypto";

-- Tenants table
CREATE TABLE tenants (
    id           char(26) PRIMARY KEY,
    name         text NOT NULL,
    status       text NOT NULL CHECK (status IN ('active', 'suspended')),
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- API keys for authentication and authorization
CREATE TABLE api_keys (
    id           char(26) PRIMARY KEY,
    tenant_id    char(26) NOT NULL REFERENCES tenants(id),
    prefix       text NOT NULL,
    secret_hash  text NOT NULL,
    scopes       text[] NOT NULL DEFAULT '{}',
    name         text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);

CREATE INDEX idx_api_keys_tenant ON api_keys(tenant_id);
CREATE UNIQUE INDEX uq_api_keys_prefix ON api_keys(prefix);

-- Endpoints for webhook delivery
CREATE TABLE endpoints (
    id           char(26) PRIMARY KEY,
    tenant_id    char(26) NOT NULL REFERENCES tenants(id),
    url          text NOT NULL,
    auth_type    text NOT NULL CHECK (auth_type IN ('none', 'basic', 'bearer', 'headers')),
    auth_config  jsonb,
    timeout_s    int NOT NULL DEFAULT 3 CHECK (timeout_s BETWEEN 1 AND 30),
    concurrency  int NOT NULL DEFAULT 8 CHECK (concurrency BETWEEN 1 AND 128),
    backoff      jsonb,
    status       text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_endpoints_tenant ON endpoints(tenant_id);
CREATE INDEX idx_endpoints_status ON endpoints(tenant_id, status);

-- Secret versions for HMAC signing
CREATE TABLE secret_versions (
    id           char(26) PRIMARY KEY,
    tenant_id    char(26) NOT NULL REFERENCES tenants(id),
    endpoint_id  char(26) REFERENCES endpoints(id),
    version      int NOT NULL,
    secret_hash  text NOT NULL,
    active       boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz
);

CREATE UNIQUE INDEX uq_secret_ver ON secret_versions(tenant_id, endpoint_id, version);
CREATE INDEX idx_secret_active ON secret_versions(tenant_id, endpoint_id, active);

-- Subscriptions define routing rules
CREATE TABLE subscriptions (
    id              char(26) PRIMARY KEY,
    tenant_id       char(26) NOT NULL REFERENCES tenants(id),
    sink_type       text NOT NULL CHECK (sink_type IN ('webhook', 'websocket', 'queue')),
    endpoint_id     char(26) REFERENCES endpoints(id),
    queue_cfg       jsonb,
    topic           text,
    event_types     text[] NOT NULL DEFAULT '{}',
    filters         jsonb,
    transform       jsonb,
    shard_key_path  text,
    status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_subs_tenant ON subscriptions(tenant_id);
CREATE INDEX idx_subs_sink ON subscriptions(tenant_id, sink_type, status);
CREATE INDEX idx_subs_endpoint ON subscriptions(endpoint_id) WHERE endpoint_id IS NOT NULL;

-- Events table (append-only, will be partitioned)
CREATE TABLE events (
    id              char(26) PRIMARY KEY,
    tenant_id       char(26) NOT NULL REFERENCES tenants(id),
    type            text NOT NULL,
    source          text,
    payload         jsonb NOT NULL,
    payload_hash    bytea NOT NULL,
    idempotency_key text,
    received_at     timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_events_tenant_time ON events(tenant_id, received_at DESC);
CREATE INDEX idx_events_tenant_idemp ON events(tenant_id, idempotency_key, received_at DESC) 
    WHERE idempotency_key IS NOT NULL;
CREATE INDEX idx_events_type_time ON events(tenant_id, type, received_at DESC);
CREATE INDEX idx_events_payload_hash ON events(tenant_id, payload_hash);

-- Scheduler tasks for durable task queue
CREATE TABLE scheduler_tasks (
    id               bigserial PRIMARY KEY,
    tenant_id        char(26) NOT NULL REFERENCES tenants(id),
    kind             text NOT NULL CHECK (kind IN ('delivery_seed', 'delivery', 'retry')),
    event_id         char(26) REFERENCES events(id),
    subscription_id  char(26) REFERENCES subscriptions(id),
    endpoint_id      char(26) REFERENCES endpoints(id),
    attempt_no       int,
    priority         int NOT NULL DEFAULT 0,
    due_at           timestamptz NOT NULL,
    status           text NOT NULL DEFAULT 'ready' CHECK (status IN ('ready', 'leased', 'done')),
    leased_by        text,
    lease_expires_at timestamptz,
    payload          jsonb,
    created_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_sched_ready ON scheduler_tasks(due_at, status) WHERE status = 'ready';
CREATE INDEX idx_sched_tenant ON scheduler_tasks(tenant_id, status, due_at);
CREATE INDEX idx_sched_lease ON scheduler_tasks(leased_by, lease_expires_at) WHERE leased_by IS NOT NULL;

-- Delivery attempts (partitioned by created_at)
CREATE TABLE delivery_attempts (
    id                bigserial,
    event_id          char(26) NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    tenant_id         char(26) NOT NULL REFERENCES tenants(id),
    subscription_id   char(26) NOT NULL REFERENCES subscriptions(id),
    endpoint_id       char(26) REFERENCES endpoints(id),
    attempt_no        int NOT NULL,
    status            text NOT NULL CHECK (status IN ('success', 'fail', 'timeout', 'circuit_open')),
    http_code         int,
    latency_ms        int,
    response_snippet  text,
    error_kind        text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY(id, created_at)
) PARTITION BY RANGE (created_at);

-- Create initial partition for current month
DO $$
DECLARE
    start_date text := to_char(date_trunc('month', now()), 'YYYY-MM-DD');
    end_date text := to_char(date_trunc('month', now()) + interval '1 month', 'YYYY-MM-DD');
    partition_name text := 'delivery_attempts_' || to_char(date_trunc('month', now()), 'YYYY_MM');
BEGIN
    EXECUTE format('CREATE TABLE %I PARTITION OF delivery_attempts FOR VALUES FROM (%L) TO (%L)', 
                   partition_name, start_date, end_date);
END $$;

CREATE INDEX idx_attempts_event ON delivery_attempts(event_id);
CREATE INDEX idx_attempts_sub_time ON delivery_attempts(subscription_id, created_at DESC);
CREATE INDEX idx_attempts_failed ON delivery_attempts(tenant_id, created_at DESC) WHERE status <> 'success';
CREATE INDEX idx_attempts_endpoint ON delivery_attempts(endpoint_id, created_at DESC) WHERE endpoint_id IS NOT NULL;

-- Dead Letter Queue for failed deliveries
CREATE TABLE dlq_items (
    id               bigserial PRIMARY KEY,
    tenant_id        char(26) NOT NULL REFERENCES tenants(id),
    event_id         char(26) NOT NULL REFERENCES events(id),
    subscription_id  char(26) NOT NULL REFERENCES subscriptions(id),
    endpoint_id      char(26) REFERENCES endpoints(id),
    last_attempt_id  bigint,
    reason           text NOT NULL,
    error_detail     text,
    created_at       timestamptz NOT NULL DEFAULT now(),
    replayed_at      timestamptz
);

CREATE INDEX idx_dlq_tenant ON dlq_items(tenant_id, created_at DESC);
CREATE INDEX idx_dlq_unreplayed ON dlq_items(tenant_id, reason, created_at DESC) WHERE replayed_at IS NULL;

-- WebSocket cursors for catch-up functionality
CREATE TABLE ws_cursors (
    id            char(26) PRIMARY KEY,
    tenant_id     char(26) NOT NULL REFERENCES tenants(id),
    topic         text NOT NULL,
    last_event_id char(26),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_ws_cursor_tenant_topic ON ws_cursors(tenant_id, topic);

-- Circuit breaker state (optional, can also be in-memory)
CREATE TABLE circuit_breaker_state (
    endpoint_id      char(26) PRIMARY KEY REFERENCES endpoints(id),
    state            text NOT NULL CHECK (state IN ('closed', 'open', 'half_open')),
    failure_count    int NOT NULL DEFAULT 0,
    last_failure_at  timestamptz,
    last_success_at  timestamptz,
    next_attempt_at  timestamptz,
    updated_at       timestamptz NOT NULL DEFAULT now()
);

-- Replay jobs tracking
CREATE TABLE replay_jobs (
    id           char(26) PRIMARY KEY,
    tenant_id    char(26) NOT NULL REFERENCES tenants(id),
    selector     jsonb NOT NULL,
    status       text NOT NULL CHECK (status IN ('running', 'completed', 'failed')),
    stats        jsonb,
    created_at   timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz
);

CREATE INDEX idx_replay_tenant ON replay_jobs(tenant_id, created_at DESC);

-- Idempotency keys for duplicate detection (24h retention)
CREATE TABLE idempotency_keys (
    tenant_id   char(26) NOT NULL REFERENCES tenants(id),
    key         text NOT NULL,
    event_id    char(26) NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, key)
);

CREATE INDEX idx_idem_created ON idempotency_keys(created_at);

-- Delivery tasks table (corrected name from scheduler_tasks)
CREATE TABLE delivery_tasks (
    id               char(26) PRIMARY KEY,
    tenant_id        char(26) NOT NULL REFERENCES tenants(id),
    event_id         char(26) NOT NULL REFERENCES events(id),
    subscription_id  char(26) NOT NULL REFERENCES subscriptions(id),
    endpoint_id      char(26) NOT NULL REFERENCES endpoints(id),
    attempt          int NOT NULL DEFAULT 0,
    status           text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'processing', 'completed', 'failed')),
    scheduled_for    timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_delivery_tasks_scheduled ON delivery_tasks(scheduled_for, status) WHERE status = 'pending';
CREATE INDEX idx_delivery_tasks_tenant ON delivery_tasks(tenant_id, status, scheduled_for);