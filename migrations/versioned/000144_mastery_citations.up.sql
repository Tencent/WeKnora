-- Migration 000144: guidance citation and like evidence.
--
-- Three tables record what an answer cited and what the person liked. A like
-- stores its allocation snapshot (how the capped gain split across the cited
-- documents) so later changes to the documents cannot rewrite history.
-- memory_citation_events is message-scoped and idempotent, letting the async
-- citation recorder retry without double counting.

CREATE TABLE IF NOT EXISTS memory_citation_events (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    subject_id VARCHAR(512) NOT NULL,
    message_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_citation_event ON memory_citation_events (tenant_id, subject_id, message_id, knowledge_id);

CREATE TABLE IF NOT EXISTS memory_citations (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    cite_count        INTEGER NOT NULL DEFAULT 0,
    last_cited_at     TIMESTAMP WITH TIME ZONE,
    created_at        TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at        TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_citation_scope
    ON memory_citations (tenant_id, subject_id, knowledge_id);

CREATE TABLE IF NOT EXISTS memory_answer_likes (
    id            VARCHAR(36) PRIMARY KEY,
    tenant_id     BIGINT NOT NULL,
    subject_id    VARCHAR(512) NOT NULL,
    message_id    VARCHAR(36) NOT NULL,
    allocations   JSONB NOT NULL,
    liked_at      TIMESTAMP WITH TIME ZONE,
    cancelled_at  TIMESTAMP WITH TIME ZONE
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_like_scope
    ON memory_answer_likes (tenant_id, subject_id, message_id);
