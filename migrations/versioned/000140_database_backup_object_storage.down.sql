ALTER TABLE database_backup_runs DROP COLUMN IF EXISTS bucket;
ALTER TABLE database_backup_runs DROP COLUMN IF EXISTS object_key;
ALTER TABLE database_backup_runs DROP COLUMN IF EXISTS storage;
