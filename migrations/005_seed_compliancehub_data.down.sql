-- Remove ComplianceHub seed data

DELETE FROM policies WHERE pack_key = 'residency_egress_v1';
DELETE FROM controls WHERE key IN (
    'edgebridge_mtls_enabled',
    'egress_ip_allowlist', 
    'dlp_mask_card',
    'residency_pinned',
    'secrets_rotation_90d',
    'backup_encrypted',
    'log_retention_365d',
    'access_review_quarterly',
    'incident_response_plan',
    'vendor_assessment'
);
DELETE FROM frameworks WHERE key IN ('soc2', 'iso27001', 'gdpr', 'dpdp', 'hipaa');