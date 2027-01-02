-- Revert 000148: restore the original BM25 index definition.
--
-- This is a downgrade of index configuration, not of data: the index is
-- rebuilt with the definition 000002 used to create. Keyword retrieval keeps
-- working, it just goes back to evaluating the ID and is_enabled filters as
-- heap filters after the BM25 scan.
--
-- Same DO-block constraint as the up migration: CREATE INDEX CONCURRENTLY
-- cannot run inside a plpgsql block, so this holds an exclusive lock on writes
-- to embeddings while the index rebuilds.
DO $$
DECLARE
    index_def TEXT;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.tables WHERE table_name = 'embeddings'
    ) THEN
        RAISE NOTICE '[Migration 000148 down] embeddings table does not exist · skipping';
        RETURN;
    END IF;

    SELECT indexdef INTO index_def
    FROM pg_indexes
    WHERE tablename = 'embeddings' AND indexname = 'embeddings_search_idx';

    -- Nothing to revert, or already reverted.
    IF index_def IS NULL OR index_def NOT LIKE '%"keyword"%' THEN
        RAISE NOTICE '[Migration 000148 down] embeddings_search_idx is already in its original form · skipping';
        RETURN;
    END IF;

    DROP INDEX embeddings_search_idx;

    CREATE INDEX embeddings_search_idx ON embeddings
    USING bm25 (id, knowledge_base_id, content, knowledge_id, chunk_id)
    WITH (
        key_field = 'id',
        text_fields = '{
            "content": {
              "tokenizer": {"type": "chinese_lindera"}
            }
        }'
    );

    RAISE NOTICE '[Migration 000148 down] Restored the original embeddings_search_idx';
END $$;
