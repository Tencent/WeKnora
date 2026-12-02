-- New native migration: immutable, workspace-scoped evaluation material only.
-- No business knowledge, indexes, task queues or historical rows are changed.
CREATE TABLE IF NOT EXISTS evaluation_dataset_versions (
 tenant_id BIGINT NOT NULL,
 dataset_id VARCHAR(64) NOT NULL,
 version VARCHAR(64) NOT NULL,
 question_count INTEGER NOT NULL,
 passage_count INTEGER NOT NULL,
 payload JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
 PRIMARY KEY (tenant_id, dataset_id, version)
);
CREATE INDEX IF NOT EXISTS idx_evaluation_dataset_versions_created
 ON evaluation_dataset_versions (tenant_id, created_at DESC);
