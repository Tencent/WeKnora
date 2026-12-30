-- Per-day knowledge usage counters. One row per (tenant, knowledge base,
-- document, day). The grain is the document on purpose: "which documents are
-- actually used" is the question the feature answers, and a per-chunk grain
-- would multiply rows by the chunk count for no extra insight. The number of
-- chunks a hit covered is kept as a counter (retrieve_chunk_hits).
--
-- Two counters are kept separate on purpose:
--   retrieve_requests  - a retrieval returned this document (deduped per request)
--   cited_answers      - an answer's references included this document
-- A document can be retrieved often and cited rarely; collapsing them would
-- hide exactly the difference the feature exists to show.
CREATE TABLE IF NOT EXISTS knowledge_usage_daily (
    -- The id is supplied by the application (NewKnowledgeUsageDaily) so the
    -- PostgreSQL and SQLite schemas stay identical; no uuid default here.
    id VARCHAR(36) PRIMARY KEY,
    tenant_id BIGINT NOT NULL,
    knowledge_base_id VARCHAR(36) NOT NULL,
    knowledge_id VARCHAR(36) NOT NULL,
    -- VARCHAR(10), not DATE: the Go field is a string and the SQLite sibling
    -- stores TEXT. A DATE column scans back as a time.Time and reaches Go as
    -- "2026-12-01T00:00:00Z" instead of the documented YYYY-MM-DD, so the
    -- dialect would leak into the wire format. Lexicographic order on
    -- YYYY-MM-DD is date order, so range filters and indexes are unaffected.
    stat_date VARCHAR(10) NOT NULL,
    -- Title snapshot so a deleted document still reads correctly in reports.
    knowledge_title VARCHAR(512) NOT NULL DEFAULT '',
    retrieve_requests INTEGER NOT NULL DEFAULT 0,
    retrieve_chunk_hits INTEGER NOT NULL DEFAULT 0,
    cited_answers INTEGER NOT NULL DEFAULT 0,
    cited_chunks INTEGER NOT NULL DEFAULT 0,
    score_sum DOUBLE PRECISION NOT NULL DEFAULT 0,
    score_count INTEGER NOT NULL DEFAULT 0,
    first_used_at TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- Idempotency: every writer upserts on this key, so a retry or a concurrent
-- increment lands on the same row instead of creating a duplicate.
CREATE UNIQUE INDEX IF NOT EXISTS uq_usage_scope
    ON knowledge_usage_daily (tenant_id, knowledge_base_id, knowledge_id, stat_date);

-- The stats endpoint always filters a KB and a date range, then orders by a
-- counter. This index serves the filter; the sort is over an already-small set.
CREATE INDEX IF NOT EXISTS idx_usage_kb_date
    ON knowledge_usage_daily (knowledge_base_id, stat_date);

-- "Zero-usage documents" is a left-join anti-pattern against this table, and the
-- tenant-wide rollup scans by tenant alone.
CREATE INDEX IF NOT EXISTS idx_usage_tenant_date
    ON knowledge_usage_daily (tenant_id, stat_date);
