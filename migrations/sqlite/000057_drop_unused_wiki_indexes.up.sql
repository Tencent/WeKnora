-- Migration: 000056_drop_unused_wiki_indexes
-- Keep the Lite schema aligned with the PostgreSQL cleanup in 000143.
-- idx_wiki_pages_parent_slug has no predicate in the codebase and
-- idx_wiki_pages_tree does not match the list query's ORDER BY.
-- idx_wiki_pages_folder_id is fully covered by idx_wiki_pages_folder
-- (knowledge_base_id, folder_id), which is retained.

DROP INDEX IF EXISTS idx_wiki_pages_parent_slug;
DROP INDEX IF EXISTS idx_wiki_pages_tree;
DROP INDEX IF EXISTS idx_wiki_pages_folder_id;
