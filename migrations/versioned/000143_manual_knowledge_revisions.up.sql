CREATE TABLE manual_knowledge_revisions (
    knowledge_id VARCHAR(36) NOT NULL REFERENCES knowledges(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    tenant_id BIGINT NOT NULL,
    title TEXT NOT NULL,
    content TEXT NOT NULL,
    status VARCHAR(16) NOT NULL,
    editor_id VARCHAR(64) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (knowledge_id, version)
);
CREATE INDEX idx_manual_revisions_tenant ON manual_knowledge_revisions(tenant_id, knowledge_id, version);
