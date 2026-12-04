-- Intentional retained-schema rollback. Older applications can write/read
-- strings in the expanded column. Restoring VARCHAR(36) or LEFT(...,36)
-- would lose synthetic-principal provenance. Keep every actor and index.
SELECT 1;
