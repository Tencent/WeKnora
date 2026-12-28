-- Per-tenant policy for IM direct messages (see versioned/000148).
-- A row exists only for tenants an operator explicitly configured. Tenants
-- without a row keep the fail-closed default: every direct message is dropped.
CREATE TABLE IF NOT EXISTS im_direct_message_policies (
    id               VARCHAR(36) PRIMARY KEY,
    tenant_id        INTEGER      NOT NULL,
    enabled          BOOLEAN      NOT NULL DEFAULT 0,
    allowed_open_ids TEXT         NOT NULL DEFAULT '[]',
    created_at       DATETIME,
    updated_at       DATETIME
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_im_dm_policy_tenant
    ON im_direct_message_policies (tenant_id);
