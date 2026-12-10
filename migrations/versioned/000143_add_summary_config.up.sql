-- Migration: 000143_add_summary_config
-- Description: Add summary_config column to knowledge_bases for admin-authored
-- requirements appended to the document summarisation system prompt.
DO $$ BEGIN RAISE NOTICE '[Migration 000143] Adding summary_config column to knowledge_bases'; END $$;

ALTER TABLE knowledge_bases ADD COLUMN IF NOT EXISTS summary_config JSONB;

COMMENT ON COLUMN knowledge_bases.summary_config IS 'Document summary instructions: {"custom_instructions": string} (at most 4000 characters, appended to the system prompt)';

DO $$ BEGIN RAISE NOTICE '[Migration 000143] summary_config column added successfully'; END $$;