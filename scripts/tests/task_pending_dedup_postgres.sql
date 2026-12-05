-- Authored-by JET
-- Run with psql -X -v ON_ERROR_STOP=1 -f scripts/tests/task_pending_dedup_postgres.sql.
-- All writes are confined to a temporary table and rolled back.
\set ON_ERROR_STOP on
BEGIN;
CREATE TEMP TABLE task_pending_ops (
    id BIGINT PRIMARY KEY,
    dedup_key VARCHAR(128) NOT NULL DEFAULT ''
);
INSERT INTO task_pending_ops VALUES (1, repeat('a', 128));
\ir ../../migrations/versioned/000141_task_pending_dedup_text.up.sql
INSERT INTO task_pending_ops VALUES
    (2, 'entity/' || repeat('long-project-name-', 20)),
    (3, 'entity/' || repeat('工程', 200));
INSERT INTO task_pending_ops (id) VALUES (4);
DO $$
BEGIN
    IF (SELECT dedup_key FROM task_pending_ops WHERE id = 1) <> repeat('a', 128)
       OR (SELECT dedup_key FROM task_pending_ops WHERE id = 2) <> 'entity/' || repeat('long-project-name-', 20)
       OR (SELECT dedup_key FROM task_pending_ops WHERE id = 3) <> 'entity/' || repeat('工程', 200)
       OR (SELECT dedup_key FROM task_pending_ops WHERE id = 4) <> '' THEN
        RAISE EXCEPTION 'Pending-operation keys must round-trip without truncation';
    END IF;
END $$;
SAVEPOINT reject_long_keys;
\set ON_ERROR_STOP off
\ir ../../migrations/versioned/000141_task_pending_dedup_text.down.sql
\set down_sqlstate :SQLSTATE
\set ON_ERROR_STOP on
ROLLBACK TO SAVEPOINT reject_long_keys;
SELECT :'down_sqlstate' = '22001' AS down_refused \gset
\if :down_refused
\else
    DO $$ BEGIN RAISE EXCEPTION 'Expected down migration to reject overlong keys with SQLSTATE 22001'; END $$;
\endif
-- Down migration is safe once long pending keys have drained.
DELETE FROM task_pending_ops WHERE id IN (2, 3);
INSERT INTO task_pending_ops VALUES (6, repeat('s', 128) || ' ');
SAVEPOINT reject_trailing_spaces;
\set ON_ERROR_STOP off
\ir ../../migrations/versioned/000141_task_pending_dedup_text.down.sql
\set down_sqlstate :SQLSTATE
\set ON_ERROR_STOP on
ROLLBACK TO SAVEPOINT reject_trailing_spaces;
SELECT :'down_sqlstate' = '22001' AS down_refused \gset
\if :down_refused
\else
    DO $$ BEGIN RAISE EXCEPTION 'Expected down migration to reject overlong keys with SQLSTATE 22001'; END $$;
\endif
DELETE FROM task_pending_ops WHERE id = 6;
\ir ../../migrations/versioned/000141_task_pending_dedup_text.down.sql
DO $$
BEGIN
    IF (SELECT atttypmod FROM pg_attribute
        WHERE attrelid = 'pg_temp.task_pending_ops'::regclass AND attname = 'dedup_key') <> 132 THEN
        RAISE EXCEPTION 'Rollback must restore VARCHAR(128)';
    END IF;
END $$;
\ir ../../migrations/versioned/000141_task_pending_dedup_text.up.sql
\ir ../../migrations/versioned/000141_task_pending_dedup_text.up.sql
INSERT INTO task_pending_ops VALUES (5, repeat('z', 1000));
ROLLBACK;
