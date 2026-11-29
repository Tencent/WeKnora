-- A disabled knowledge base is paused, not deleted: its parsed content
-- stays, but retrieval, datasource sync and new parses skip it (issue #6110).
-- Mirrors migrations/versioned/000138_kb_is_disabled.
ALTER TABLE knowledge_bases ADD COLUMN is_disabled BOOLEAN NOT NULL DEFAULT FALSE;
