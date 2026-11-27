-- Migration: 000138_database_backup_runs
-- Platform database backup / restore history. The dump files themselves live
-- on the host (release-agent backup_dir); this table records who triggered a
-- run, what file it produced, and the outcome so the SystemAdmin UI can show
-- failures that never produced a file.
--
-- trigger_type instead of trigger: TRIGGER is a keyword in SQLite (and reads
-- badly in queries), so the column is named explicitly.

CREATE TABLE IF NOT EXISTS database_backup_runs (
    id           BIGSERIAL PRIMARY KEY,
    filename     VARCHAR(255) NOT NULL DEFAULT '',
    trigger_type VARCHAR(16)  NOT NULL DEFAULT 'manual',
    status       VARCHAR(16)  NOT NULL DEFAULT 'running',
    size_bytes   BIGINT       NOT NULL DEFAULT 0,
    error        TEXT         NOT NULL DEFAULT '',
    created_by   VARCHAR(64)  NOT NULL DEFAULT '',
    started_at   TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
    finished_at  TIMESTAMP WITH TIME ZONE
);

CREATE INDEX IF NOT EXISTS idx_database_backup_runs_started_at
    ON database_backup_runs (started_at DESC);
