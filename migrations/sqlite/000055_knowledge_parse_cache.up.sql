-- Mirrors versioned migration 000139_knowledge_parse_cache.
ALTER TABLE knowledges ADD COLUMN parse_cache_path VARCHAR(2048) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN parse_cache_fingerprint VARCHAR(64) NOT NULL DEFAULT '';
