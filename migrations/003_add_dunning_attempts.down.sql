-- Drop dunning attempts table and related objects
DROP TRIGGER IF EXISTS update_dunning_attempts_updated_at ON dunning_attempts;
DROP TABLE IF EXISTS dunning_attempts;