-- Migration: 000143_drop_unused_wiki_indexes
-- Description: Drop wiki_pages indexes that no query can use. Runtime list
--              filtering now uses case-insensitive substring matching (ILIKE)
--              on title/content/aliases, so the 'simple' tsvector index never
--              matched Chinese text and only added write amplification.
--
--              idx_wiki_pages_source_refs_text scored zero scans: the runtime
--              predicate is source_refs::text LIKE, which a tsvector index
--              cannot serve.
--              idx_wiki_pages_parent_slug has no predicate in the codebase.
--              idx_wiki_pages_tree does not match List's ORDER BY (category
--              rank expression first) and is never chosen by the planner.
--              idx_wiki_pages_folder_id is fully covered by the existing
--              idx_wiki_pages_folder (knowledge_base_id, folder_id).
--
--              idx_wiki_pages_folder, idx_wiki_pages_title_trgm (which backs
--              the title ILIKE branch), and idx_wiki_pages_source_refs are kept.

DO $$ BEGIN RAISE NOTICE '[Migration 000143] Dropping unused wiki_pages indexes'; END $$;

DROP INDEX IF EXISTS idx_wiki_pages_fulltext;
DROP INDEX IF EXISTS idx_wiki_pages_source_refs_text;
DROP INDEX IF EXISTS idx_wiki_pages_tree;
DROP INDEX IF EXISTS idx_wiki_pages_parent_slug;
DROP INDEX IF EXISTS idx_wiki_pages_folder_id;

DO $$ BEGIN RAISE NOTICE '[Migration 000143] Unused wiki_pages indexes dropped'; END $$;
