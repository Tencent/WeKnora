-- SQLite's native stream deliberately skips PostgreSQL-only 3053-3055.
CREATE TABLE IF NOT EXISTS evaluation_dataset_versions (
 tenant_id INTEGER NOT NULL,
 dataset_id TEXT NOT NULL,
 version TEXT NOT NULL,
 question_count INTEGER NOT NULL,
 passage_count INTEGER NOT NULL,
 payload TEXT NOT NULL,
 created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY (tenant_id, dataset_id, version)
);
CREATE INDEX IF NOT EXISTS idx_evaluation_dataset_versions_created
 ON evaluation_dataset_versions (tenant_id, created_at DESC);
