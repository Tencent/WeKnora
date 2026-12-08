-- Historical folders are deliberately not inferred to be AI generated.
ALTER TABLE wiki_folders ADD COLUMN IF NOT EXISTS origin VARCHAR(16) NOT NULL DEFAULT 'unknown';
ALTER TABLE wiki_folders ADD COLUMN IF NOT EXISTS retain_empty BOOLEAN NOT NULL DEFAULT TRUE;
