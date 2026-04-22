-- +goose Up
ALTER TABLE services
    ADD COLUMN IF NOT EXISTS health_fail_threshold INTEGER NOT NULL DEFAULT 3;

COMMENT ON COLUMN services.health_fail_threshold IS
    'Consecutive health check failures before service is deactivated';

-- +goose Down
ALTER TABLE services DROP COLUMN IF EXISTS health_fail_threshold;
