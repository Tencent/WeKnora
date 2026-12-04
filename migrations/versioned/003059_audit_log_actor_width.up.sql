-- Adapted from Tencent/WeKnora c54b5d14530e16af062ca82177608126b0b28645
-- (#4929, upstream000135). Preserve opaque mcp-UUID40/embed-UUID42 actors.
-- Retain an already wider/unbounded column; never narrow operator data.
DO $$
DECLARE
    actor_type TEXT;
    actor_typmod INTEGER;
BEGIN
    LOCK TABLE audit_logs IN ACCESS EXCLUSIVE MODE;
    SELECT t.typname, a.atttypmod INTO actor_type, actor_typmod
    FROM pg_attribute a JOIN pg_type t ON t.oid = a.atttypid
    WHERE a.attrelid = 'audit_logs'::regclass
      AND a.attname = 'actor_user_id' AND NOT a.attisdropped;

    IF actor_type = 'varchar' AND actor_typmod > 0 AND actor_typmod < 68 THEN
        ALTER TABLE audit_logs ALTER COLUMN actor_user_id TYPE VARCHAR(64);
    ELSIF actor_type NOT IN ('varchar', 'text') OR actor_type IS NULL THEN
        RAISE EXCEPTION 'Unsupported audit_logs.actor_user_id type; retain data for inspection';
    END IF;
END $$;
