-- Authored-by JET
-- Wiki finalize tasks use full page slugs as deduplication keys. These can
-- exceed 128 characters; truncating them would merge unrelated operations.
ALTER TABLE task_pending_ops ALTER COLUMN dedup_key TYPE TEXT;
