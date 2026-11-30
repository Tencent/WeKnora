-- Persist the DocReader output per document so a reparse that does not change
-- the source file (only chunking parameters) can replay the parsed markdown
-- and inline images instead of paying the parser again.
--
-- parse_cache_fingerprint is a sha256 over the parser inputs (file hash, file
-- type, parser engine and effective engine overrides). The cache is only
-- replayed when the stored fingerprint matches the inputs of the current run,
-- so switching engine or file invalidates it implicitly.
ALTER TABLE knowledges ADD COLUMN parse_cache_path VARCHAR(2048) NOT NULL DEFAULT '';
ALTER TABLE knowledges ADD COLUMN parse_cache_fingerprint VARCHAR(64) NOT NULL DEFAULT '';
