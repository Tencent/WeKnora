-- Generated model output is private recovery data, not published Wiki content.
-- There is intentionally no HTTP/MCP read endpoint for this table.
CREATE TABLE IF NOT EXISTS wiki_generation_checkpoints (
 checkpoint_key VARCHAR(64) PRIMARY KEY,
 application_key VARCHAR(64) NOT NULL,
 tenant_id BIGINT NOT NULL,
 knowledge_base_id VARCHAR(64) NOT NULL,
 page_slug TEXT NOT NULL,
 input_fingerprints JSONB NOT NULL,
 state VARCHAR(32) NOT NULL CHECK(state IN ('pending','generating','generated','persistence_pending','persisted','failed')),
 owner_token VARCHAR(32) NOT NULL,
 batch_token VARCHAR(32) NOT NULL,
 result_json JSONB,
 result_sha256 VARCHAR(64),
 persisted_page_id VARCHAR(64),
 persisted_page_etag VARCHAR(64),
 last_error_class VARCHAR(64),
 generation_attempts INTEGER NOT NULL DEFAULT 0,
 reuse_attempts INTEGER NOT NULL DEFAULT 0 CHECK(reuse_attempts>=0),
 restored BOOLEAN NOT NULL DEFAULT FALSE,
 completed_acknowledgements BIGINT NOT NULL DEFAULT 0 CHECK(completed_acknowledgements>=0),
 generation_completed_at TIMESTAMPTZ,
 last_reused_at TIMESTAMPTZ,
 persisted_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_wiki_generation_application
 ON wiki_generation_checkpoints (tenant_id,knowledge_base_id,application_key,state);
CREATE INDEX IF NOT EXISTS idx_wiki_generation_page_batch
 ON wiki_generation_checkpoints (persisted_page_id,batch_token,state);
CREATE INDEX IF NOT EXISTS idx_wiki_generation_source_page
 ON wiki_generation_checkpoints (tenant_id,knowledge_base_id,page_slug);
