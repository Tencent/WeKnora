-- Per-day knowledge usage counters. See the PostgreSQL sibling
-- (migrations/versioned/000138_knowledge_usage.up.sql) for the rationale behind
-- the grain and the two separate counters.
--
-- SQLite has no uuid_generate_v4() and no DATE type: stat_date is stored as a
-- TEXT 'YYYY-MM-DD' so it sorts and groups identically, and the id is supplied
-- by the application rather than a column default.
CREATE TABLE IF NOT EXISTS knowledge_usage_daily (
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    stat_date TEXT NOT NULL,
    knowledge_title VARCHAR(512) NOT NULL DEFAULT '',
    retrieve_requests INTEGER NOT NULL DEFAULT 0,
    retrieve_chunk_hits INTEGER NOT NULL DEFAULT 0,
    cited_answers INTEGER NOT NULL DEFAULT 0,
    cited_chunks INTEGER NOT NULL DEFAULT 0,
    score_sum REAL NOT NULL DEFAULT 0,
    score_count INTEGER NOT NULL DEFAULT 0,
    first_used_at DATETIME,
    last_used_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_usage_scope
    ON knowledge_usage_daily (tenant_id, knowledge_base_id, knowledge_id, stat_date);

CREATE INDEX IF NOT EXISTS idx_usage_kb_date
    ON knowledge_usage_daily (knowledge_base_id, stat_date);

CREATE INDEX IF NOT EXISTS idx_usage_tenant_date
    ON knowledge_usage_daily (tenant_id, stat_date);
