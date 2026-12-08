CREATE TABLE document_share_links (
    id VARCHAR(36) PRIMARY KEY,
    knowledge_id VARCHAR(36) NOT NULL REFERENCES knowledges(id) ON DELETE CASCADE,
    knowledge_base_id VARCHAR(36) NOT NULL REFERENCES knowledge_bases(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL,
    issuer_user_id VARCHAR(36) NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    recipient_user_id VARCHAR(36) REFERENCES users(id) ON DELETE CASCADE,
    recipient_email VARCHAR(255) NOT NULL DEFAULT '',
    token_hash VARCHAR(64) NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    CHECK ((recipient_user_id IS NULL AND recipient_email = '') OR
           (recipient_user_id IS NOT NULL AND recipient_email <> '')),
    CHECK (expires_at > created_at)
);

CREATE INDEX idx_document_share_links_document
    ON document_share_links(knowledge_id, issuer_user_id, created_at DESC);
