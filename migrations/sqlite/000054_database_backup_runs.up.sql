-- Mirrors versioned migration 000138_database_backup_runs.

CREATE TABLE IF NOT EXISTS database_backup_runs (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    filename     VARCHAR(255) NOT NULL DEFAULT '',
    trigger_type VARCHAR(16)  NOT NULL DEFAULT 'manual',
    status       VARCHAR(16)  NOT NULL DEFAULT 'running',
    size_bytes   INTEGER      NOT NULL DEFAULT 0,
    error        TEXT         NOT NULL DEFAULT '',
    created_by   VARCHAR(64)  NOT NULL DEFAULT '',
    started_at   DATETIME     NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at  DATETIME
);

CREATE INDEX IF NOT EXISTS idx_database_backup_runs_started_at
    ON database_backup_runs (started_at DESC);
