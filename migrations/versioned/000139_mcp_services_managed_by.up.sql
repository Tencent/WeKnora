-- Migration: 000139_mcp_services_managed_by
-- Add `managed_by` to `mcp_services` so the config/builtin_mcp.yaml loader can
-- own its builtin rows (managed_by='yaml') without touching rows created via
-- the UI/API or inserted by hand, which keep the empty default. Mirrors
-- 000052_models_managed_by. Idempotent.

DO $$ BEGIN RAISE NOTICE '[Migration 000139] Adding mcp_services.managed_by column'; END $$;

ALTER TABLE mcp_services
    ADD COLUMN IF NOT EXISTS managed_by VARCHAR(32) NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_mcp_services_managed_by_yaml
    ON mcp_services (managed_by)
    WHERE managed_by <> '';

DO $$ BEGIN RAISE NOTICE '[Migration 000139] Done'; END $$;
