-- Migration: 000143_wiki_pages_fulltext_title (rollback)
DROP INDEX CONCURRENTLY IF EXISTS idx_wiki_pages_fulltext_title;
