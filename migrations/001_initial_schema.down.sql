-- Drop tables in reverse order (respect foreign key dependencies)
DROP TABLE IF EXISTS replay_jobs;
DROP TABLE IF EXISTS circuit_breaker_state;
DROP TABLE IF EXISTS ws_cursors;
DROP TABLE IF EXISTS dlq_items;
DROP TABLE IF EXISTS delivery_attempts;
DROP TABLE IF EXISTS scheduler_tasks;
DROP TABLE IF EXISTS events;
DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS secret_versions;
DROP TABLE IF EXISTS endpoints;
DROP TABLE IF EXISTS api_keys;
DROP TABLE IF EXISTS tenants;

-- Drop extensions if needed
-- DROP EXTENSION IF EXISTS "pgcrypto";