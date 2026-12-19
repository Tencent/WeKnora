BEGIN;
DO $$ BEGIN RAISE EXCEPTION 'external ACL bindings require controlled rollback'; END $$;
COMMIT;
