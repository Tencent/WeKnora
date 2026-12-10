-- Migration: 000143_drop_unused_wiki_indexes (rollback)
-- Recreate the indexes removed by the up migration so an older binary that
-- still emits the full-text query keeps its original planner options.

DO $$ BEGIN RAISE NOTICE '[Migration 000143 DOWN] Restoring wiki_pages indexes'; END $$;

CREATE INDEX IF NOT EXISTS idx_wiki_pages_fulltext
    ON wiki_pages USING GIN (to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, '')));

CREATE INDEX IF NOT EXISTS idx_wiki_pages_source_refs_text
    ON wiki_pages USING GIN (to_tsvector('simple', source_refs::text));

CREATE INDEX IF NOT EXISTS idx_wiki_pages_tree
    ON wiki_pages (knowledge_base_id, page_type, wiki_path, sort_order, title);

CREATE INDEX IF NOT EXISTS idx_wiki_pages_parent_slug
    ON wiki_pages (knowledge_base_id, parent_slug);

CREATE INDEX IF NOT EXISTS idx_wiki_pages_folder_id
    ON wiki_pages (folder_id);

DO $$ BEGIN RAISE NOTICE '[Migration 000143 DOWN] wiki_pages indexes restored'; END $$;
