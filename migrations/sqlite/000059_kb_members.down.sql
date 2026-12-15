-- Down migration: 000059_kb_members
DROP TABLE IF EXISTS kb_members;
ALTER TABLE knowledge_bases DROP COLUMN visibility;
