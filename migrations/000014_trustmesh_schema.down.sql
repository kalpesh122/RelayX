-- Rollback TrustMesh Enterprise schema

-- Drop views first
DROP VIEW IF EXISTS pending_receipts;
DROP VIEW IF EXISTS expired_quarantine;
DROP VIEW IF EXISTS active_dlp_policies;

-- Drop triggers
DROP TRIGGER IF EXISTS update_dlp_policies_updated_at ON dlp_policies;
DROP TRIGGER IF EXISTS update_byok_keys_updated_at ON byok_keys;
DROP TRIGGER IF EXISTS update_residency_policies_updated_at ON residency_policies;
DROP TRIGGER IF EXISTS update_egress_control_rules_updated_at ON egress_control_rules;

-- Drop function
DROP FUNCTION IF EXISTS update_updated_at_column();

-- Drop tables in reverse dependency order
DROP TABLE IF EXISTS audit_log;
DROP TABLE IF EXISTS egress_control_rules;
DROP TABLE IF EXISTS quarantined_deliveries;
DROP TABLE IF EXISTS residency_policies;
DROP TABLE IF EXISTS byok_keys;
DROP TABLE IF EXISTS dlp_policies;
DROP TABLE IF EXISTS merkle_blocks;
DROP TABLE IF EXISTS pod_receipts;