-- Migration 000148: make the BM25 index push the retrieval filters down
--
-- KeywordsRetrieve (internal/application/repository/retriever/postgres) filters
-- embeddings by knowledge_base_id / knowledge_id / tag_id (IN lists) and by
-- is_enabled, then matches content with ParadeDB's ||| operator. Only content
-- was given a tokenizer; every other column fell back to the default tokenizer,
-- so `=` / `IN` could not be pushed into the index and ParadeDB evaluated them
-- as heap filters after the BM25 scan.
--
-- On a 16.8M-row / 101 GB embeddings table that turned a keyword lookup into a
-- 7.4 s query reading 28 GB of shared buffers to return 0 rows: the content
-- match selected a large candidate set and every candidate was then fetched
-- from the columnar store just to test the two filters.
--
-- Configuring the ID columns with the `keyword` tokenizer (one token per whole
-- value) turns the IN lists into term_set queries inside the index, and adding
-- is_enabled turns `(is_enabled IS NULL OR is_enabled = true)` into a boolean
-- should clause inside the index instead of a heap filter.
--
-- Verified on paradedb/paradedb:v0.25.11-pg17: after the rebuild the same query
-- reports knowledge_base_id / tag_id / is_enabled inside the Tantivy query
-- rather than in heap_filter, and the plan no longer fetches candidate rows to
-- evaluate them.
--
-- CONCURRENTLY is not used because plpgsql DO blocks open an implicit
-- transaction and CREATE INDEX CONCURRENTLY cannot run inside one. On a large
-- table an operator should build the replacement index manually first, then
-- this block becomes a no-op:
--
--   CREATE INDEX CONCURRENTLY embeddings_search_idx_new ON embeddings
--   USING bm25 (id, knowledge_base_id, content, knowledge_id, chunk_id,
--               tag_id, is_enabled)
--   WITH (key_field = 'id', text_fields = '{...same as below...}');
--   DROP INDEX CONCURRENTLY embeddings_search_idx;
--   ALTER INDEX embeddings_search_idx_new RENAME TO embeddings_search_idx;
--
-- Without that pre-build the DROP/CREATE below holds an exclusive lock on
-- writes to embeddings for the duration of the build.
--
-- Guarded on the table's existence like 000007 / 000059 / 000084: deployments
-- whose RETRIEVE_DRIVER excludes postgres never create it.
DO $$
DECLARE
    index_def TEXT;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.tables WHERE table_name = 'embeddings'
    ) THEN
        RAISE NOTICE '[Migration 000148] embeddings table does not exist · skipping';
        RETURN;
    END IF;

    SELECT indexdef INTO index_def
    FROM pg_indexes
    WHERE tablename = 'embeddings' AND indexname = 'embeddings_search_idx';

    -- Already rebuilt (by this migration, by an operator pre-build, or by a
    -- fresh install)? The keyword tokenizer is the marker: the old definition
    -- has no tokenizer for any column but content.
    IF index_def IS NOT NULL AND index_def LIKE '%"keyword"%' THEN
        RAISE NOTICE '[Migration 000148] embeddings_search_idx already pushes filters down · skipping';
        RETURN;
    END IF;

    IF index_def IS NOT NULL THEN
        RAISE NOTICE '[Migration 000148] Dropping the old embeddings_search_idx...';
        DROP INDEX embeddings_search_idx;
    END IF;

    RAISE NOTICE '[Migration 000148] Creating embeddings_search_idx with keyword tokenizers...';

    CREATE INDEX embeddings_search_idx ON embeddings
    USING bm25 (id, knowledge_base_id, content, knowledge_id, chunk_id, tag_id, is_enabled)
    WITH (
        key_field = 'id',
        text_fields = '{
            "content":           {"tokenizer": {"type": "chinese_lindera"}},
            "knowledge_base_id": {"tokenizer": {"type": "keyword"}},
            "knowledge_id":      {"tokenizer": {"type": "keyword"}},
            "chunk_id":          {"tokenizer": {"type": "keyword"}},
            "tag_id":            {"tokenizer": {"type": "keyword"}}
        }'
    );

    RAISE NOTICE '[Migration 000148] Rebuilt embeddings_search_idx';
END $$;
