-- Down migration: 000143_kb_members
-- L3 rollback drops the member rows and the visibility column; export
-- kb_members and knowledge_bases(id, visibility) first.
DROP TABLE IF EXISTS kb_members;
ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS visibility;
