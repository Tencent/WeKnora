-- Migration: 000143_add_summary_config (rollback)
-- Description: Remove summary_config column from knowledge_bases.
DO $$ BEGIN RAISE NOTICE '[Migration 000143] Removing summary_config column from knowledge_bases'; END $$;

ALTER TABLE knowledge_bases DROP COLUMN IF EXISTS summary_config;

DO $$ BEGIN RAISE NOTICE '[Migration 000143] summary_config column removed successfully'; END $$;