-- Migration 000146: optional workspace-owned PostgreSQL for the knowledge
-- content plane, plus the one-way decision about where that content lives.
-- workspace_store_config is stored encrypted at rest by ConnectionConfig.Value
-- (AES-GCM for password/api_key) and never returned by a JSON endpoint.
-- data_store_mode is NULL (undecided: no knowledge base created yet),
-- 'primary' or 'dedicated'; both non-NULL values are terminal.
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS workspace_store_config JSONB;
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS data_store_mode VARCHAR(16);

-- Every pre-existing workspace already lives on the primary database, so the
-- binding window (new, empty workspaces only) is closed for all of them.
UPDATE tenants SET data_store_mode = 'primary' WHERE data_store_mode IS NULL;

COMMENT ON COLUMN tenants.workspace_store_config IS 'Workspace-owned PG for chunks/chunk_revisions/chunk_images/embeddings; NULL uses the app default DB. Sensitive fields AES-GCM encrypted.';
COMMENT ON COLUMN tenants.data_store_mode IS 'Terminal data-store decision: NULL (undecided), primary or dedicated.';
