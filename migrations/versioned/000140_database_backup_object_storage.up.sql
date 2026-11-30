-- Migration: 000140_database_backup_object_storage
-- Database dumps can now live in an object store (MinIO) instead of the host
-- backup_dir. The dump is still produced by the host release-agent (pg_dump
-- must match the server major version); the app uploads it and records where
-- it went so list/delete/restore know whether to talk to the agent or MinIO.

ALTER TABLE database_backup_runs ADD COLUMN storage VARCHAR(16) NOT NULL DEFAULT 'local';
ALTER TABLE database_backup_runs ADD COLUMN object_key VARCHAR(512) NOT NULL DEFAULT '';
ALTER TABLE database_backup_runs ADD COLUMN bucket VARCHAR(255) NOT NULL DEFAULT '';
