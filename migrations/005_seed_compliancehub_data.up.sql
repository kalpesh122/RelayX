-- Seed data for ComplianceHub frameworks and controls

-- Insert compliance frameworks
INSERT INTO frameworks (id, key, name) VALUES 
('01HXMPLE1SOC2FRAMEWORK001', 'soc2', 'SOC 2 Type II'),
('01HXMPLE1ISO27001FRMWK001', 'iso27001', 'ISO 27001:2022'),
('01HXMPLE1GDPRFRAMEWORK001', 'gdpr', 'EU GDPR'),
('01HXMPLE1DPDPFRAMEWORK001', 'dpdp', 'India DPDP Act'),
('01HXMPLE1HIPAAFRAMEWK001', 'hipaa', 'HIPAA Security Rule');

-- Insert core automated controls
INSERT INTO controls (id, key, title, kind, description, mapping) VALUES 
('01HXMPLE1EDGEBRIDGEMTLS01', 'edgebridge_mtls_enabled', 'EdgeBridge mTLS Enforcement', 'automated', 
 'Ensures all EdgeBridge agents enforce mutual TLS for secure communication',
 '[
   {"framework_key": "soc2", "clause": "CC6.1", "weight": 1.0},
   {"framework_key": "iso27001", "clause": "A.13.1.1", "weight": 1.0}
 ]'),
 
('01HXMPLE1EGRESSIPALLOWL01', 'egress_ip_allowlist', 'Egress IP Allowlist Control', 'automated',
 'Verifies egress traffic is restricted to predefined IP ranges per region',
 '[
   {"framework_key": "soc2", "clause": "CC6.7", "weight": 0.8},
   {"framework_key": "iso27001", "clause": "A.13.1.3", "weight": 1.0}
 ]'),

('01HXMPLE1DLPMASKCARD001', 'dlp_mask_card', 'DLP Card Number Masking', 'automated',
 'Ensures DLP policies mask credit card numbers in payload fields',
 '[
   {"framework_key": "soc2", "clause": "CC6.3", "weight": 1.0},
   {"framework_key": "gdpr", "clause": "Art. 32", "weight": 0.9}
 ]'),

('01HXMPLE1RESIDENCYPINN01', 'residency_pinned', 'Data Residency Pinning', 'automated',
 'Validates data residency matches subscription region requirements',
 '[
   {"framework_key": "gdpr", "clause": "Art. 44", "weight": 1.0},
   {"framework_key": "dpdp", "clause": "Sec. 16", "weight": 1.0}
 ]'),

('01HXMPLE1SECRETSROT90D01', 'secrets_rotation_90d', 'Secrets Rotation 90 Days', 'automated',
 'Ensures cryptographic keys and secrets are rotated within 90 days',
 '[
   {"framework_key": "soc2", "clause": "CC6.1", "weight": 0.9},
   {"framework_key": "iso27001", "clause": "A.10.1.2", "weight": 1.0}
 ]'),

('01HXMPLE1BACKUPENCRYPTED1', 'backup_encrypted', 'Backup Encryption', 'automated',
 'Validates all backup data is encrypted at rest and in transit',
 '[
   {"framework_key": "soc2", "clause": "CC6.1", "weight": 1.0},
   {"framework_key": "hipaa", "clause": "164.312(a)(2)(iv)", "weight": 1.0}
 ]'),

('01HXMPLE1LOGRETENTION001', 'log_retention_365d', 'Log Retention 365 Days', 'automated',
 'Ensures audit logs are retained for minimum 365 days',
 '[
   {"framework_key": "soc2", "clause": "CC5.2", "weight": 0.8},
   {"framework_key": "iso27001", "clause": "A.12.4.1", "weight": 0.9}
 ]'),

('01HXMPLE1ACCESSREVIEW001', 'access_review_quarterly', 'Quarterly Access Review', 'manual',
 'Quarterly review of user access rights and permissions',
 '[
   {"framework_key": "soc2", "clause": "CC6.2", "weight": 1.0},
   {"framework_key": "iso27001", "clause": "A.9.2.5", "weight": 0.9}
 ]'),

('01HXMPLE1INCIDENTRESP001', 'incident_response_plan', 'Incident Response Plan', 'manual',
 'Documented and tested incident response procedures',
 '[
   {"framework_key": "soc2", "clause": "CC7.4", "weight": 1.0},
   {"framework_key": "iso27001", "clause": "A.16.1.1", "weight": 1.0}
 ]'),

('01HXMPLE1VENDORASSE001', 'vendor_assessment', 'Vendor Risk Assessment', 'manual',
 'Risk assessment of third-party vendors handling sensitive data',
 '[
   {"framework_key": "soc2", "clause": "CC9.1", "weight": 0.8},
   {"framework_key": "gdpr", "clause": "Art. 28", "weight": 1.0}
 ]');

-- Insert default policy pack
INSERT INTO policies (id, tenant_id, pack_key, json, active) VALUES 
('01HXMPLE1DEFPOLPACK001', 'default', 'residency_egress_v1', '{
  "policy_key": "residency_egress_v1",
  "description": "Default residency and egress control policy",
  "rules": [
    {
      "when": { "subscription.region": "EU" },
      "require": [
        "edgebridge.mtls == true",
        "edgebridge.egress_ip in [\"203.0.113.0/24\"]",
        "trustmesh.residency == \"eu-central-1\""
      ]
    },
    {
      "when": { "subscription.region": "US" },
      "require": [
        "edgebridge.mtls == true",
        "edgebridge.egress_ip in [\"198.51.100.0/24\"]",
        "trustmesh.residency == \"us-east-1\""
      ]
    },
    {
      "when": { "subscription.region": "APAC" },
      "require": [
        "edgebridge.mtls == true",
        "edgebridge.egress_ip in [\"192.0.2.0/24\"]",
        "trustmesh.residency == \"asia-south1\""
      ]
    }
  ]
}', true);