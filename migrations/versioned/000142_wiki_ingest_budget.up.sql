ALTER TABLE wiki_ingest_page_progress ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wiki_ingest_page_progress ADD COLUMN correction BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE wiki_ingest_page_progress ADD COLUMN handed_off BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE wiki_ingest_plans ADD COLUMN lock_waits INTEGER NOT NULL DEFAULT 0;

-- One current result per source. Only a failed run retains a resumable snapshot.
CREATE TABLE wiki_ingest_results (
    knowledge_id VARCHAR(128) PRIMARY KEY REFERENCES knowledges(id) ON DELETE CASCADE,
    tenant_id BIGINT NOT NULL,
    knowledge_base_id VARCHAR(64) NOT NULL,
    source_attempt INTEGER NOT NULL,
    pending_op_id BIGINT NOT NULL,
    status TEXT NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    model_calls BIGINT NOT NULL DEFAULT 0,
    reported_calls BIGINT NOT NULL DEFAULT 0,
    tokens BIGINT NOT NULL DEFAULT 0,
    page_retries INTEGER NOT NULL DEFAULT 0,
    pages_done INTEGER NOT NULL DEFAULT 0,
    pages_total INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    dead_letter_id BIGINT,
    checkpoint JSONB,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP
);
