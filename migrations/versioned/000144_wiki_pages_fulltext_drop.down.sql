-- Migration: 000144_wiki_pages_fulltext_drop (rollback)
-- Restores the original 000037 index. Single statement: CONCURRENTLY cannot
-- run in a transaction block.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_wiki_pages_fulltext
    ON wiki_pages USING GIN (to_tsvector('simple', coalesce(title, '') || ' ' || coalesce(content, '')));
