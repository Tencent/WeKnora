-- Down migration for 000138_mcp_services_managed_by.

DROP INDEX IF EXISTS idx_mcp_services_managed_by_yaml;

ALTER TABLE mcp_services DROP COLUMN IF EXISTS managed_by;
