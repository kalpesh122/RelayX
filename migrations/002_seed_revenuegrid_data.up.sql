-- Seed data for RevenueGrid
-- Sample products, features, and plans for Veriduct pillars

-- TrustMesh Product
INSERT INTO products (id, name, description) VALUES 
('550e8400-e29b-41d4-a716-446655440001', 'TrustMesh', 'Identity resolution and verification');

-- TrustMesh Features
INSERT INTO features (id, product_id, name, description, feature_type) VALUES 
('550e8400-e29b-41d4-a716-446655440101', '550e8400-e29b-41d4-a716-446655440001', 'Identity Resolution', 'Resolve identities across data sources', 'usage'),
('550e8400-e29b-41d4-a716-446655440102', '550e8400-e29b-41d4-a716-446655440001', 'Identity Verification', 'Verify identity authenticity', 'usage'),
('550e8400-e29b-41d4-a716-446655440103', '550e8400-e29b-41d4-a716-446655440001', 'Active Identities', 'Number of active identities tracked', 'quota');

-- TrustMesh Metrics
INSERT INTO metrics (id, feature_id, name, description, unit, aggregation_method) VALUES 
('550e8400-e29b-41d4-a716-446655440201', '550e8400-e29b-41d4-a716-446655440101', 'resolution_requests', 'Identity resolution API calls', 'requests', 'sum'),
('550e8400-e29b-41d4-a716-446655440202', '550e8400-e29b-41d4-a716-446655440102', 'verification_requests', 'Identity verification API calls', 'requests', 'sum'),
('550e8400-e29b-41d4-a716-446655440203', '550e8400-e29b-41d4-a716-446655440103', 'active_identities', 'Number of active identities', 'count', 'max');

-- EdgeBridge Product
INSERT INTO products (id, name, description) VALUES 
('550e8400-e29b-41d4-a716-446655440002', 'EdgeBridge', 'Edge computing and data synchronization');

-- EdgeBridge Features
INSERT INTO features (id, product_id, name, description, feature_type) VALUES 
('550e8400-e29b-41d4-a716-446655440104', '550e8400-e29b-41d4-a716-446655440002', 'Data Sync', 'Synchronize data across edge nodes', 'usage'),
('550e8400-e29b-41d4-a716-446655440105', '550e8400-e29b-41d4-a716-446655440002', 'Edge Compute', 'Execute computations at edge', 'usage'),
('550e8400-e29b-41d4-a716-446655440106', '550e8400-e29b-41d4-a716-446655440002', 'Edge Nodes', 'Number of active edge nodes', 'quota');

-- EdgeBridge Metrics
INSERT INTO metrics (id, feature_id, name, description, unit, aggregation_method) VALUES 
('550e8400-e29b-41d4-a716-446655440204', '550e8400-e29b-41d4-a716-446655440104', 'data_transferred_gb', 'Data transferred in GB', 'gigabytes', 'sum'),
('550e8400-e29b-41d4-a716-446655440205', '550e8400-e29b-41d4-a716-446655440105', 'compute_hours', 'Edge compute hours used', 'hours', 'sum'),
('550e8400-e29b-41d4-a716-446655440206', '550e8400-e29b-41d4-a716-446655440106', 'active_nodes', 'Number of active edge nodes', 'count', 'max');

-- ContractGuard Product
INSERT INTO products (id, name, description) VALUES 
('550e8400-e29b-41d4-a716-446655440003', 'ContractGuard', 'Smart contract security and verification');

-- ContractGuard Features
INSERT INTO features (id, product_id, name, description, feature_type) VALUES 
('550e8400-e29b-41d4-a716-446655440107', '550e8400-e29b-41d4-a716-446655440003', 'Contract Verification', 'Verify smart contract security', 'usage'),
('550e8400-e29b-41d4-a716-446655440108', '550e8400-e29b-41d4-a716-446655440003', 'Audit Reports', 'Generate security audit reports', 'usage'),
('550e8400-e29b-41d4-a716-446655440109', '550e8400-e29b-41d4-a716-446655440003', 'Monitored Contracts', 'Number of contracts under monitoring', 'quota');

-- ContractGuard Metrics
INSERT INTO metrics (id, feature_id, name, description, unit, aggregation_method) VALUES 
('550e8400-e29b-41d4-a716-446655440207', '550e8400-e29b-41d4-a716-446655440107', 'verification_scans', 'Contract verification scans', 'scans', 'sum'),
('550e8400-e29b-41d4-a716-446655440208', '550e8400-e29b-41d4-a716-446655440108', 'audit_reports', 'Audit reports generated', 'reports', 'sum'),
('550e8400-e29b-41d4-a716-446655440209', '550e8400-e29b-41d4-a716-446655440109', 'monitored_contracts', 'Number of monitored contracts', 'count', 'max');

-- TraceGraph Product
INSERT INTO products (id, name, description) VALUES 
('550e8400-e29b-41d4-a716-446655440004', 'TraceGraph', 'Data lineage and privacy orchestration');

-- TraceGraph Features
INSERT INTO features (id, product_id, name, description, feature_type) VALUES 
('550e8400-e29b-41d4-a716-446655440110', '550e8400-e29b-41d4-a716-446655440004', 'Data Tracing', 'Trace data lineage and flow', 'usage'),
('550e8400-e29b-41d4-a716-446655440111', '550e8400-e29b-41d4-a716-446655440004', 'Privacy Erasure', 'Execute privacy erasure requests', 'usage'),
('550e8400-e29b-41d4-a716-446655440112', '550e8400-e29b-41d4-a716-446655440004', 'Traced Entities', 'Number of entities under lineage tracing', 'quota');

-- TraceGraph Metrics
INSERT INTO metrics (id, feature_id, name, description, unit, aggregation_method) VALUES 
('550e8400-e29b-41d4-a716-446655440210', '550e8400-e29b-41d4-a716-446655440110', 'trace_lookups', 'Data lineage lookups', 'lookups', 'sum'),
('550e8400-e29b-41d4-a716-446655440211', '550e8400-e29b-41d4-a716-446655440111', 'erasure_requests', 'Privacy erasure requests', 'requests', 'sum'),
('550e8400-e29b-41d4-a716-446655440212', '550e8400-e29b-41d4-a716-446655440112', 'traced_entities', 'Number of traced entities', 'count', 'max');

-- Pricing Plans
INSERT INTO plans (id, name, description, billing_cycle, trial_period_days) VALUES 
('550e8400-e29b-41d4-a716-446655440301', 'Starter', 'Perfect for small teams getting started', 'monthly', 14),
('550e8400-e29b-41d4-a716-446655440302', 'Professional', 'For growing businesses with advanced needs', 'monthly', 14),
('550e8400-e29b-41d4-a716-446655440303', 'Enterprise', 'For large organizations with custom requirements', 'monthly', 30);

-- Pricing Tiers for Starter Plan
INSERT INTO pricing_tiers (plan_id, feature_id, tier_type, base_price, unit_price, max_units) VALUES 
-- TrustMesh
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440101', 'tiered', 0, 0.01, 10000),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440102', 'tiered', 0, 0.02, 5000),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440103', 'flat', 10, null, 1000),
-- EdgeBridge
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440104', 'tiered', 0, 0.05, 100),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440105', 'tiered', 0, 0.10, 100),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440106', 'flat', 15, null, 10),
-- ContractGuard
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440107', 'tiered', 0, 0.50, 100),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440108', 'tiered', 0, 1.00, 50),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440109', 'flat', 20, null, 50),
-- TraceGraph
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440110', 'tiered', 0, 0.03, 5000),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440111', 'tiered', 0, 0.25, 200),
('550e8400-e29b-41d4-a716-446655440301', '550e8400-e29b-41d4-a716-446655440112', 'flat', 25, null, 10000);

-- Sample Coupon
INSERT INTO coupons (id, code, name, discount_type, discount_value, max_redemptions, valid_from, valid_until, applicable_plans) VALUES 
('550e8400-e29b-41d4-a716-446655440401', 'WELCOME20', '20% Welcome Discount', 'percentage', 20, 1000, now(), now() + interval '90 days', '{550e8400-e29b-41d4-a716-446655440301,550e8400-e29b-41d4-a716-446655440302}');