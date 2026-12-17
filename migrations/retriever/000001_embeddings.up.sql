-- Retriever migration 000001: the complete retrieval schema for a
-- retrieval-only database (typically a workspace-owned chunk store):
-- the final embeddings shape plus its BM25 keyword index. Consolidates the
-- primary database's 000002 / 000007 / 000112 so a fresh store does not need
-- the whole business migration history. The caller probes capabilities
-- (workspacedb.Capabilities.RetrievalReady) before running this set, so a store
-- always gets both the table and the index in one version.
-- HNSW indexes are NOT built here: the table is empty and ensureHNSWIndex
-- creates them on first write for the embedding dimension in use.

CREATE EXTENSION IF NOT EXISTS vector;

CREATE TABLE IF NOT EXISTS embeddings (
    id SERIAL PRIMARY KEY,
    created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,

    source_id VARCHAR(64) NOT NULL,
    source_type INTEGER NOT NULL,
    chunk_id VARCHAR(64),
    knowledge_id VARCHAR(64),
    knowledge_base_id VARCHAR(64),
    tag_id VARCHAR(36),
    content TEXT,
    dimension INTEGER NOT NULL,
    embedding halfvec,
    is_enabled BOOLEAN DEFAULT TRUE
);

CREATE UNIQUE INDEX IF NOT EXISTS embeddings_unique_source ON embeddings(source_id, source_type);
CREATE INDEX IF NOT EXISTS idx_embeddings_is_enabled ON embeddings(is_enabled);
CREATE INDEX IF NOT EXISTS idx_embeddings_knowledge_base_id ON embeddings(knowledge_base_id);
CREATE INDEX IF NOT EXISTS idx_embeddings_tag_id ON embeddings(tag_id);
CREATE INDEX IF NOT EXISTS idx_embeddings_knowledge_id ON embeddings(knowledge_id);
CREATE INDEX IF NOT EXISTS idx_embeddings_chunk_id ON embeddings(chunk_id);

-- pg_search (ParadeDB) is the only supported "bm25" backend. Capability
-- probing is read-only; a missing extension must fail loudly instead of
-- leaving keyword search empty.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = 'embeddings_search_idx') THEN
        RAISE NOTICE '[Retriever 000001] embeddings_search_idx already exists';
        RETURN;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM information_schema.tables
                   WHERE table_schema = 'public' AND table_name = 'embeddings') THEN
        RAISE EXCEPTION 'retriever migration 000001 must create the embeddings table first';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_search')
       AND NOT EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'pg_search') THEN
        RAISE EXCEPTION 'no keyword backend available: install pg_search (ParadeDB)';
    END IF;

    CREATE EXTENSION IF NOT EXISTS pg_search;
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
    RAISE NOTICE '[Retriever 000001] Created ParadeDB BM25 index';
END $$;
