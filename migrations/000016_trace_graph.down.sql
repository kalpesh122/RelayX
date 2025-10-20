-- Rollback TraceGraph schema

-- Drop materialized view
DROP MATERIALIZED VIEW IF EXISTS vendor_field_stats;

-- Drop view
DROP VIEW IF EXISTS lineage_with_vendors;

-- Drop functions
DROP FUNCTION IF EXISTS insert_lineage_with_identity(CHAR(26), BIGINT, CHAR(26), CHAR(26), CHAR(26), CHAR(26), TEXT, TIMESTAMPTZ, BIGINT, JSONB, JSONB);
DROP FUNCTION IF EXISTS upsert_identity_index(CHAR(26), TEXT, BYTEA);
DROP FUNCTION IF EXISTS update_updated_at_column();

-- Drop triggers
DROP TRIGGER IF EXISTS update_vendor_catalog_updated_at ON vendor_catalog;
DROP TRIGGER IF EXISTS update_erasure_tasks_updated_at ON erasure_tasks;

-- Drop tables in dependency order
DROP TABLE IF EXISTS trace_retention;
DROP TABLE IF EXISTS erasure_tasks;
DROP TABLE IF EXISTS erasure_campaigns;
DROP TABLE IF EXISTS endpoint_vendor_map;
DROP TABLE IF EXISTS vendor_catalog;
DROP TABLE IF EXISTS identity_index;
DROP TABLE IF EXISTS lineage_fields;

-- Drop all partitions first
DROP TABLE IF EXISTS lineage_events_2024_12;
DROP TABLE IF EXISTS lineage_events_2025_01;
DROP TABLE IF EXISTS lineage_events_2025_02;
DROP TABLE IF EXISTS lineage_events_2025_03;
DROP TABLE IF EXISTS lineage_events_2025_04;
DROP TABLE IF EXISTS lineage_events_2025_05;
DROP TABLE IF EXISTS lineage_events_2025_06;
DROP TABLE IF EXISTS lineage_events_2025_07;
DROP TABLE IF EXISTS lineage_events_2025_08;
DROP TABLE IF EXISTS lineage_events_2025_09;
DROP TABLE IF EXISTS lineage_events_2025_10;
DROP TABLE IF EXISTS lineage_events_2025_11;
DROP TABLE IF EXISTS lineage_events_2025_12;

-- Drop main partitioned table
DROP TABLE IF EXISTS lineage_events;