DROP INDEX IF EXISTS idx_knowledges_valid_until;
DROP INDEX IF EXISTS idx_knowledges_valid_from;

ALTER TABLE knowledges DROP COLUMN valid_until;
ALTER TABLE knowledges DROP COLUMN valid_from;
