-- Knowledge guidance page-view ledgers (Lite). Mirrors versioned 000143.

CREATE TABLE IF NOT EXISTS memory_page_views (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL,
    view_count        INTEGER NOT NULL DEFAULT 0,
    total_duration    INTEGER NOT NULL DEFAULT 0,
    last_view_at      DATETIME,
    created_at        DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_view_scope
    ON memory_page_views (tenant_id, subject_id, knowledge_base_id, slug);

CREATE TABLE IF NOT EXISTS memory_mastery_daily (
    id                VARCHAR(36) PRIMARY KEY,
    tenant_id         INTEGER NOT NULL,
    subject_id        VARCHAR(512) NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL DEFAULT '',
    slug              VARCHAR(255) NOT NULL,
    event_type        VARCHAR(16) NOT NULL,
    event_date        TEXT NOT NULL,
    event_count       INTEGER NOT NULL DEFAULT 0,
    duration_sum      INTEGER NOT NULL DEFAULT 0,
    updated_at        DATETIME DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_mastery_daily_scope
    ON memory_mastery_daily (tenant_id, subject_id, knowledge_base_id, slug, event_type, event_date);
