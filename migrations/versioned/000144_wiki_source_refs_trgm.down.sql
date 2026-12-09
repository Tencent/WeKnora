-- Rollback: drop the trigram index added by 000144. The dead tsvector index
-- is NOT recreated: #6901 (000143) already established it can never serve the
-- runtime predicate, so rolling back returns to the post-000143 state.

DO $$ BEGIN RAISE NOTICE '[Migration 000144 DOWN] Dropping source_refs trigram index'; END $$;

DROP INDEX IF EXISTS idx_wiki_pages_source_refs_trgm;

DO $$ BEGIN RAISE NOTICE '[Migration 000144 DOWN] reverted'; END $$;
