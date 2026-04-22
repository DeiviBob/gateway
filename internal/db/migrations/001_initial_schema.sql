-- +goose Up
CREATE TABLE IF NOT EXISTS services (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name                TEXT UNIQUE NOT NULL,
    version             TEXT NOT NULL,
    upstream_url        TEXT NOT NULL,
    health_path         TEXT NOT NULL DEFAULT '/health',
    is_active           BOOLEAN NOT NULL DEFAULT true,
    api_version         TEXT NOT NULL DEFAULT 'v1',
    cb_max_failures     INTEGER NOT NULL DEFAULT 5,
    cb_cooldown_seconds INTEGER NOT NULL DEFAULT 30,
    registered_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS routes (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    service_id      UUID NOT NULL REFERENCES services(id) ON DELETE CASCADE,
    path_pattern    TEXT NOT NULL,
    upstream_url    TEXT NOT NULL,
    allowed_methods TEXT[] NOT NULL DEFAULT '{}',
    strip_prefix    BOOLEAN NOT NULL DEFAULT true,
    auth_type       TEXT NOT NULL DEFAULT 'jwt',
    auth_scopes     TEXT[] NOT NULL DEFAULT '{}',
    rate_limit_rpm  INTEGER NOT NULL DEFAULT 0,
    timeout_ms      INTEGER NOT NULL DEFAULT 5000,
    retry_count     INTEGER NOT NULL DEFAULT 2,
    filters         JSONB NOT NULL DEFAULT '[]',
    weight          INTEGER NOT NULL DEFAULT 100
);

CREATE TABLE IF NOT EXISTS api_keys (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    key_hash     TEXT UNIQUE NOT NULL,
    service_id   UUID REFERENCES services(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    scopes       TEXT[] NOT NULL DEFAULT '{}',
    is_active    BOOLEAN NOT NULL DEFAULT true,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ
);

-- +goose Down
DROP TABLE IF EXISTS api_keys;
DROP TABLE IF EXISTS routes;
DROP TABLE IF EXISTS services;
