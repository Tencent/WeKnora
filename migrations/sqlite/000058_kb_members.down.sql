-- Down migration: 000057_kb_members
DROP TABLE IF EXISTS kb_members;
ALTER TABLE knowledge_bases DROP COLUMN visibility;
