-- Migration: 000056_drop_unused_wiki_indexes (rollback)
-- Recreate the indexes removed by the up migration.

CREATE INDEX IF NOT EXISTS idx_wiki_pages_parent_slug
    ON wiki_pages (knowledge_base_id, parent_slug);

CREATE INDEX IF NOT EXISTS idx_wiki_pages_tree
    ON wiki_pages (knowledge_base_id, page_type, wiki_path, sort_order, title);

CREATE INDEX IF NOT EXISTS idx_wiki_pages_folder_id
    ON wiki_pages (folder_id);
