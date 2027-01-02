-- Per-tenant policy for IM direct messages (see sqlite/000062).
-- A row exists only for tenants an operator explicitly configured. Tenants
-- without a row keep the fail-closed default: every direct message is dropped.
CREATE TABLE IF NOT EXISTS im_direct_message_policies (
    id               VARCHAR(36)  PRIMARY KEY,
    tenant_id        BIGINT       NOT NULL,
    enabled          BOOLEAN      NOT NULL DEFAULT false,
    allowed_open_ids TEXT         NOT NULL DEFAULT '[]',
    created_at       TIMESTAMPTZ,
    updated_at       TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_im_dm_policy_tenant
    ON im_direct_message_policies (tenant_id);
