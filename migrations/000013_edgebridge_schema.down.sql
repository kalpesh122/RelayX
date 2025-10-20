-- Rollback EdgeBridge schema

-- Drop views
DROP VIEW IF EXISTS edge_agent_health;
DROP VIEW IF EXISTS edge_inbox_stats;

-- Drop indexes
DROP INDEX CONCURRENTLY IF EXISTS idx_edge_agent_tokens_prefix;
DROP INDEX CONCURRENTLY IF EXISTS idx_edge_agents_tenant;
DROP INDEX CONCURRENTLY IF EXISTS idx_edge_messages_lease_expiry;
DROP INDEX CONCURRENTLY IF EXISTS idx_edge_messages_tenant_partition;

-- Drop functions
DROP FUNCTION IF EXISTS cleanup_expired_edge_messages(INTEGER);
DROP FUNCTION IF EXISTS advance_inbox_offset(UUID, INTEGER, BIGINT);

-- Drop triggers
DROP TRIGGER IF EXISTS update_edge_agents_updated_at ON edge_agents;
DROP TRIGGER IF EXISTS update_edge_inboxes_updated_at ON edge_inboxes;
DROP FUNCTION IF EXISTS update_updated_at_column();

-- Drop tables (in reverse dependency order)
DROP TABLE IF EXISTS edge_delivery_attempts;
DROP TABLE IF EXISTS edge_agent_inboxes;
DROP TABLE IF EXISTS edge_agent_tokens;
DROP TABLE IF EXISTS edge_agents;
DROP TABLE IF EXISTS edge_messages;
DROP TABLE IF EXISTS edge_inbox_offsets;
DROP TABLE IF EXISTS edge_inboxes;