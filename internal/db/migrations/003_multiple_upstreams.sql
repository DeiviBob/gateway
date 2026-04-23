-- +goose Up
ALTER TABLE routes ADD COLUMN IF NOT EXISTS upstream_urls TEXT[] NOT NULL DEFAULT '{}';

-- Migra el upstream_url existente al nuevo array
UPDATE routes SET upstream_urls = ARRAY[upstream_url] WHERE upstream_urls = '{}';

-- +goose Down
ALTER TABLE routes DROP COLUMN IF EXISTS upstream_urls;
