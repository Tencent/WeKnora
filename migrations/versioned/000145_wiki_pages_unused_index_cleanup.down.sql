-- Migration: 000145_wiki_pages_unused_index_cleanup (rollback)
-- Recreates the dropped indexes exactly as their origin migrations defined
-- them and restores the default autovacuum settings for wiki_pages.
CREATE INDEX IF NOT EXISTS idx_wiki_pages_source_refs_text
    ON wiki_pages USING GIN (to_tsvector('simple', source_refs::text));
CREATE INDEX IF NOT EXISTS idx_wiki_pages_parent_slug
    ON wiki_pages (knowledge_base_id, parent_slug);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_tree
    ON wiki_pages (knowledge_base_id, page_type, wiki_path, sort_order, title);
CREATE INDEX IF NOT EXISTS idx_wiki_pages_folder_id
    ON wiki_pages (folder_id);

ALTER TABLE wiki_pages RESET (
    autovacuum_vacuum_scale_factor,
    autovacuum_vacuum_threshold
);
