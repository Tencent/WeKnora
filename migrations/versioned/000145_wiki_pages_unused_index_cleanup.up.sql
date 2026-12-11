-- Migration: 000145_wiki_pages_unused_index_cleanup
-- Drops wiki_pages indexes that no query ever selected (production statistics
-- show idx_scan = 0 over the table's lifetime), and tunes autovacuum for this
-- hot-update table:
--
-- - idx_wiki_pages_source_refs_text (000041): GIN over
--   to_tsvector('simple', source_refs::text). Consumers match source_refs via
--   jsonb containment or a plain text LIKE (wikiSourceRefsMatchPredicate);
--   a tsvector GIN serves neither, so the planner never used it.
-- - idx_wiki_pages_tree (000037/000061): column order
--   (knowledge_base_id, page_type, wiki_path, sort_order, title) matches no
--   ORDER BY in the code; the only wiki_path sort leads with a
--   CASE WHEN category_path expression the index cannot serve.
-- - idx_wiki_pages_parent_slug (000037/000061): parent_slug is written and
--   projected but never used as a filter.
-- - idx_wiki_pages_folder_id (000061): every folder_id filter in the code is
--   paired with knowledge_base_id = ?, covered by idx_wiki_pages_folder
--   (knowledge_base_id, folder_id).
--
-- Plain DROP INDEX is a metadata-fast catalog change; it needs no CONCURRENTLY.
DROP INDEX IF EXISTS idx_wiki_pages_source_refs_text;
DROP INDEX IF EXISTS idx_wiki_pages_tree;
DROP INDEX IF EXISTS idx_wiki_pages_parent_slug;
DROP INDEX IF EXISTS idx_wiki_pages_folder_id;

-- wiki_pages is rewritten far more often than rows are inserted (wiki compile
-- pipeline updates, metadata writes), and every GIN index on the table blocks
-- HOT updates when any indexed column changes. The defaults let dead tuples
-- and the GIN pending list pile up between autovacuum runs; lower the scale
-- factor and raise the threshold so vacuums run on a steadier cadence.
ALTER TABLE wiki_pages SET (
    autovacuum_vacuum_scale_factor = 0.02,
    autovacuum_vacuum_threshold = 20000
);
