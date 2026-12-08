DROP TABLE IF EXISTS kb_member_shares;
ALTER TABLE knowledge_bases DROP COLUMN member_share_default_permission;
ALTER TABLE knowledge_bases DROP COLUMN member_sharing_enabled;
