-- Migration: 000143_drop_unused_wiki_indexes
-- Description: Drop wiki_pages indexes that no query can use. Runtime list
--              filtering now uses case-insensitive substring matching
--              (LOWER(...) LIKE LOWER(...) ESCAPE '\') on title, content, and
--              aliases; the old 'simple' tsvector index never segmented
--              consecutive CJK text and only added write amplification.
--
--              idx_wiki_pages_source_refs_text scored zero scans: the runtime
--              predicate is source_refs::text LIKE, which a tsvector index
--              cannot serve.
--              idx_wiki_pages_parent_slug has no predicate in the codebase.
--              idx_wiki_pages_tree does not match List/ListByTypeLight's
--              ORDER BY (category rank expression first) and is never chosen.
--              idx_wiki_pages_folder_id is redundant with the composite
--              idx_wiki_pages_folder (knowledge_base_id, folder_id). Upgraded
--              databases that ran an older 000037 before idx_wiki_pages_folder
--              was added only got idx_wiki_pages_folder_id from 000061, so
--              ensure the composite index exists before dropping it.
--
--              idx_wiki_pages_folder, idx_wiki_pages_title_trgm (which backs
--              FindSimilarPages), and idx_wiki_pages_source_refs are kept.

DO $$ BEGIN RAISE NOTICE '[Migration 000143] Dropping unused wiki_pages indexes'; END $$;

CREATE INDEX IF NOT EXISTS idx_wiki_pages_folder
    ON wiki_pages (knowledge_base_id, folder_id);

DROP INDEX IF EXISTS idx_wiki_pages_fulltext;
DROP INDEX IF EXISTS idx_wiki_pages_source_refs_text;
DROP INDEX IF EXISTS idx_wiki_pages_tree;
DROP INDEX IF EXISTS idx_wiki_pages_parent_slug;
DROP INDEX IF EXISTS idx_wiki_pages_folder_id;

DO $$ BEGIN RAISE NOTICE '[Migration 000143] Unused wiki_pages indexes dropped'; END $$;
