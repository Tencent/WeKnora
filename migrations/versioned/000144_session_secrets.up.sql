-- Write-only values an API caller attaches to one session. They are sent as
-- request headers to the MCP services whose auth_config.dynamic_headers map
-- them, and are never returned by an endpoint or shown to the model.
CREATE TABLE IF NOT EXISTS session_secrets (
    tenant_id        BIGINT      NOT NULL,
    session_id       VARCHAR(36) NOT NULL,
    name             VARCHAR(64) NOT NULL,
    secret_encrypted TEXT        NOT NULL,
    expires_at       TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (session_id, name)
);

COMMENT ON COLUMN session_secrets.secret_encrypted IS 'AES-GCM encrypted. Never returned by any endpoint.';

-- Sessions are soft-deleted, so a foreign key would never cascade; the
-- retention sweep removes expired rows and rows of deleted sessions.
CREATE INDEX IF NOT EXISTS idx_session_secrets_expires_at
    ON session_secrets (expires_at) WHERE expires_at IS NOT NULL;
