-- Mirrors versioned migration 000140_database_backup_object_storage.

ALTER TABLE database_backup_runs ADD COLUMN storage VARCHAR(16) NOT NULL DEFAULT 'local';
ALTER TABLE database_backup_runs ADD COLUMN object_key VARCHAR(512) NOT NULL DEFAULT '';
ALTER TABLE database_backup_runs ADD COLUMN bucket VARCHAR(255) NOT NULL DEFAULT '';
