-- Guidance citation and like evidence (Lite). Mirrors versioned 000144.

CREATE TABLE IF NOT EXISTS memory_citation_events (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id INTEGER NOT NULL,
    subject_id VARCHAR(512) NOT NULL,
    message_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_citation_event ON memory_citation_events (tenant_id, subject_id, message_id, knowledge_id);

CREATE TABLE IF NOT EXISTS memory_citations (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_id      VARCHAR(36) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    cite_count        INTEGER NOT NULL DEFAULT 0,
    last_cited_at     DATETIME,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_citation_scope
    ON memory_citations (tenant_id, subject_id, knowledge_id);

CREATE TABLE IF NOT EXISTS memory_answer_likes (
    id            VARCHAR(36) PRIMARY KEY,
    tenant_id     INTEGER NOT NULL,
    subject_id    VARCHAR(512) NOT NULL,
    message_id    VARCHAR(36) NOT NULL,
    allocations   TEXT NOT NULL,
    liked_at      DATETIME,
    cancelled_at  DATETIME
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_like_scope
    ON memory_answer_likes (tenant_id, subject_id, message_id);
