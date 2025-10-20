-- Drop RevenueGrid schema in reverse dependency order

DROP TRIGGER IF EXISTS update_payments_updated_at ON payments;
DROP TRIGGER IF EXISTS update_invoices_updated_at ON invoices;
DROP TRIGGER IF EXISTS update_usage_snapshots_updated_at ON usage_snapshots;
DROP TRIGGER IF EXISTS update_credits_updated_at ON credits;
DROP TRIGGER IF EXISTS update_coupons_updated_at ON coupons;
DROP TRIGGER IF EXISTS update_pricing_overrides_updated_at ON pricing_overrides;
DROP TRIGGER IF EXISTS update_entitlements_updated_at ON entitlements;
DROP TRIGGER IF EXISTS update_subscriptions_updated_at ON subscriptions;
DROP TRIGGER IF EXISTS update_customers_updated_at ON customers;
DROP TRIGGER IF EXISTS update_pricing_tiers_updated_at ON pricing_tiers;
DROP TRIGGER IF EXISTS update_plans_updated_at ON plans;
DROP TRIGGER IF EXISTS update_metrics_updated_at ON metrics;
DROP TRIGGER IF EXISTS update_features_updated_at ON features;
DROP TRIGGER IF EXISTS update_products_updated_at ON products;

DROP FUNCTION IF EXISTS update_updated_at_column();

DROP TABLE IF EXISTS payments;
DROP TABLE IF EXISTS invoices;
DROP TABLE IF EXISTS usage_snapshots;
DROP TABLE IF EXISTS metering_events;
DROP TABLE IF EXISTS credits;
DROP TABLE IF EXISTS coupons;
DROP TABLE IF EXISTS pricing_overrides;
DROP TABLE IF EXISTS entitlements;
DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS customers;
DROP TABLE IF EXISTS pricing_tiers;
DROP TABLE IF EXISTS plans;
DROP TABLE IF EXISTS metrics;
DROP TABLE IF EXISTS features;
DROP TABLE IF EXISTS products;