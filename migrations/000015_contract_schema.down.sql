-- Rollback ContractGuard schema

-- Drop views
DROP VIEW IF EXISTS active_contracts;
DROP VIEW IF EXISTS running_canaries;

-- Drop functions
DROP FUNCTION IF EXISTS get_active_schema_version(CHAR(26));
DROP FUNCTION IF EXISTS update_updated_at_column();

-- Drop triggers
DROP TRIGGER IF EXISTS update_contract_policies_updated_at ON contract_policies;
DROP TRIGGER IF EXISTS update_canaries_updated_at ON canaries;
DROP TRIGGER IF EXISTS update_sim_jobs_updated_at ON sim_jobs;

-- Drop tables in reverse dependency order
DROP TABLE IF EXISTS shadow_queue;
DROP TABLE IF EXISTS contract_metrics;
DROP TABLE IF EXISTS sim_jobs;
DROP TABLE IF EXISTS canaries;
DROP TABLE IF EXISTS contract_policies;
DROP TABLE IF EXISTS consumer_contracts;
DROP TABLE IF EXISTS version_maps;
DROP TABLE IF EXISTS schema_versions;
DROP TABLE IF EXISTS schemas;