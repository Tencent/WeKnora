-- Authored-by JET
-- Reject every overlong key, including trailing spaces PostgreSQL would
-- otherwise truncate. The lock keeps the check and narrowing atomic.
DO $$
BEGIN
    LOCK TABLE task_pending_ops IN ACCESS EXCLUSIVE MODE;
    IF EXISTS (SELECT 1 FROM task_pending_ops WHERE char_length(dedup_key) > 128) THEN
        RAISE EXCEPTION 'Cannot narrow dedup_key while keys longer than 128 characters remain'
            USING ERRCODE = '22001';
    END IF;
    ALTER TABLE task_pending_ops ALTER COLUMN dedup_key TYPE VARCHAR(128);
END $$;
