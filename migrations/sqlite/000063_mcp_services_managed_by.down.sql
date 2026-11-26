DROP INDEX IF EXISTS idx_mcp_services_managed_by;
ALTER TABLE mcp_services DROP COLUMN managed_by;
