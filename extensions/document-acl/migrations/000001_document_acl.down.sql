-- Rolling back to a server that ignores document ACL can expose protected data.
-- A controlled data migration and a compatible application version are required.
DO $$
BEGIN
    RAISE EXCEPTION 'document ACL migration cannot be rolled back automatically';
END $$;
