-- Migration: 000143_kb_members
-- KB-level access control, data layer only (PR-A): the column defaults to
-- 'tenant' so every existing KB keeps its current workspace-wide visibility,
-- and kb_members stays empty until the member management API ships.

ALTER TABLE knowledge_bases
    ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'tenant'
    CHECK (visibility IN ('tenant', 'members'));

-- tenant_id is denormalised from knowledge_bases.tenant_id: a KB never moves
-- between tenants, and the member list filter is then a single index lookup
-- instead of a join. Only the server fills it in.
CREATE TABLE IF NOT EXISTS kb_members (
    id           BIGSERIAL PRIMARY KEY,
    tenant_id    BIGINT NOT NULL,
    kb_id        VARCHAR(36) NOT NULL,
    subject_type VARCHAR(16) NOT NULL DEFAULT 'user',
    subject_id   VARCHAR(36) NOT NULL,
    role         VARCHAR(16) NOT NULL,
    created_by   VARCHAR(36) NOT NULL DEFAULT '',
    created_at   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    deleted_at   TIMESTAMP WITH TIME ZONE
);

-- One active membership per (KB, subject). Removing a member soft-deletes the
-- row and re-adding inserts a new one, keeping the historical row for audit.
CREATE UNIQUE INDEX IF NOT EXISTS idx_kb_members_subject_unique
    ON kb_members(kb_id, subject_type, subject_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_kb_members_tenant_subject
    ON kb_members(tenant_id, subject_type, subject_id) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_kb_members_kb_role
    ON kb_members(kb_id, role) WHERE deleted_at IS NULL;
