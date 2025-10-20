-- Drop ComplianceHub schema in reverse dependency order

DROP TRIGGER IF EXISTS update_auditor_sessions_updated_at ON auditor_sessions;
DROP TRIGGER IF EXISTS update_dpia_updated_at ON dpia;
DROP TRIGGER IF EXISTS update_vendors_updated_at ON vendors;
DROP TRIGGER IF EXISTS update_audit_packs_updated_at ON audit_packs;
DROP TRIGGER IF EXISTS update_evidence_updated_at ON evidence;
DROP TRIGGER IF EXISTS update_violations_updated_at ON violations;
DROP TRIGGER IF EXISTS update_policies_updated_at ON policies;
DROP TRIGGER IF EXISTS update_control_status_updated_at ON control_status;
DROP TRIGGER IF EXISTS update_controls_updated_at ON controls;
DROP TRIGGER IF EXISTS update_frameworks_updated_at ON frameworks;

DROP TABLE IF EXISTS auditor_sessions;
DROP TABLE IF EXISTS dpia;
DROP TABLE IF EXISTS vendors;
DROP TABLE IF EXISTS audit_packs;
DROP TABLE IF EXISTS evidence;
DROP TABLE IF EXISTS violations;
DROP TABLE IF EXISTS policies;
DROP TABLE IF EXISTS control_status;
DROP TABLE IF EXISTS controls;
DROP TABLE IF EXISTS frameworks;