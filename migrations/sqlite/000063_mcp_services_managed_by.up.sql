-- Add `managed_by` to `mcp_services` so the config/builtin_mcp.yaml loader can
-- own its built-in rows (managed_by='yaml') without touching rows created via
-- the UI/API or inserted by hand, which keep the empty default.
ALTER TABLE mcp_services ADD COLUMN managed_by VARCHAR(32) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_mcp_services_managed_by ON mcp_services(managed_by);
