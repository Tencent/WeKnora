-- Migration: 000143_wiki_pages_fulltext_title
-- Replaces the 000037 title+content full-text index with a title-only one.
--
-- The 'simple' tokenizer does not segment CJK text: a Chinese title becomes a
-- single lexeme, so the new index only answers word-shaped (mostly Latin)
-- title queries, while CJK and substring queries are served by the ILIKE
-- branches of the list keyword filter and by idx_wiki_pages_title_trgm.
-- Indexing titles only keeps that FTS role at a tiny fraction of the cost of
-- the old index, which mirrored nearly the whole content column
-- (000144 drops it).
--
-- CONCURRENTLY cannot run in a transaction block, so this file must hold
-- exactly this one statement (same pattern as 000106).
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_wiki_pages_fulltext_title
    ON wiki_pages USING GIN (to_tsvector('simple', coalesce(title, '')));
