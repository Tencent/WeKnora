BEGIN;
DO $$ BEGIN
    RAISE EXCEPTION 'document ACL migration cannot be rolled back automatically';
END $$;
COMMIT;
