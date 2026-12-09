-- Migration 000143: knowledge guidance page-view ledgers.
--
-- Two tables carry the page-view side of the personal-knowledge-state overlay:
-- the folded per-page view row and the daily bucket the water level decays
-- along. Both are scoped by (tenant_id, subject_id) and stay decoupled from
-- memory_doc_affinity (which the reranker keeps reading), so deleting a
-- person's learning profile never disturbs retrieval personalization.

CREATE TABLE IF NOT EXISTS memory_page_views (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL,
    view_count        INTEGER NOT NULL DEFAULT 0,
    total_duration    BIGINT NOT NULL DEFAULT 0,
    last_view_at      TIMESTAMP WITH TIME ZONE,
    created_at        TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at        TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_view_scope
    ON memory_page_views (tenant_id, subject_id, knowledge_base_id, slug);

CREATE TABLE IF NOT EXISTS memory_mastery_daily (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         BIGINT NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL,
    event_type        VARCHAR(16) NOT NULL,
    event_date        DATE NOT NULL,
    event_count       INTEGER NOT NULL DEFAULT 0,
    duration_sum      BIGINT NOT NULL DEFAULT 0,
    updated_at        TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_daily_scope
    ON memory_mastery_daily (tenant_id, subject_id, knowledge_base_id, slug, event_type, event_date);
