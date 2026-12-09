-- Add a trigram GIN index on wiki_pages.source_refs so the legacy
-- "knowledgeID|title" LIKE branch becomes indexable (follow-up to #6901).
--
-- 000041 created idx_wiki_pages_source_refs_text as a tsvector GIN index
-- intending it to back the runtime LIKE lookup; a tsvector index serves
-- lexeme matching (@@), not substring LIKE, so it never scanned. #6901
-- (migration 000143) correctly dropped that dead index. However the runtime
-- predicate still ORs containment with text LIKE: with no index serving the
-- LIKE branch, the planner cannot use the containment GIN either, and every
-- source-ref lookup degrades to a sequential scan over the whole KB. At
-- 100k+ pages this is ~20ms per lookup versus ~2ms with an index; inside
-- wiki ingest batches the accumulated latency exhausts per-batch deadlines
-- and stalls the queue (observed: 6+ hours with no new pages while ops
-- accumulated).
--
-- A trigram GIN index (pg_trgm) serves non-left-anchored LIKE patterns, so
-- both branches of the OR predicate become indexable (BitmapOr). The legacy
-- "knowledgeID|title" ref form stays covered by the LIKE branch.
--
-- Idempotent: IF EXISTS / IF NOT EXISTS make this safe where an operator
-- already created the trigram index as a manual mitigation, and where the
-- tsvector index was already dropped by 000143.

DO $$ BEGIN RAISE NOTICE '[Migration 000144] Replacing dead tsvector source_refs index with trigram GIN'; END $$;

CREATE EXTENSION IF NOT EXISTS pg_trgm;

DROP INDEX IF EXISTS idx_wiki_pages_source_refs_text;

CREATE INDEX IF NOT EXISTS idx_wiki_pages_source_refs_trgm
    ON wiki_pages USING GIN ((source_refs::text) gin_trgm_ops);

DO $$ BEGIN RAISE NOTICE '[Migration 000144] source_refs trigram index in place'; END $$;
