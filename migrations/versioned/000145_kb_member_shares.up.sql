ALTER TABLE knowledge_bases ADD COLUMN member_sharing_enabled BOOLEAN NOT NULL DEFAULT FALSE;

ALTER TABLE knowledge_bases ADD COLUMN member_share_default_permission VARCHAR(10) NOT NULL
    DEFAULT 'viewer' CHECK (member_share_default_permission IN ('viewer', 'editor'));

CREATE TABLE kb_member_shares (
    id VARCHAR(36) PRIMARY KEY,
    knowledge_base_id VARCHAR(36) NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    permission VARCHAR(10) NOT NULL CHECK (permission IN ('viewer', 'editor')),
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    accepted_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX idx_kb_member_shares_current
    ON kb_member_shares(knowledge_base_id, user_id) WHERE revoked_at IS NULL;
CREATE INDEX idx_kb_member_shares_recipient
    ON kb_member_shares(user_id, knowledge_base_id) WHERE accepted_at IS NOT NULL AND revoked_at IS NULL;
