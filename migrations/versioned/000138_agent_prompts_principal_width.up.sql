-- Migration: 000138_agent_prompts_principal_width
-- Widens agent_prompts.user_id and resolved_by to VARCHAR(512) to match
-- sessions.user_id and mcp_oauth_tokens.principal_id.
--
-- Synthetic principals stored on agent prompts (such as
-- "embed_user:<tenant>:<channel-uuid>:<visitor-id>" or
-- "embed_session:<tenant>:<channel-uuid>:<session-uuid>") exceed VARCHAR(64),
-- causing PostgreSQL INSERT failures (SQLSTATE 22001) before the first MCP
-- OAuth or tool approval prompt can be emitted.
DO $$ BEGIN RAISE NOTICE '[Migration 000138] Widening agent_prompts user_id and resolved_by to VARCHAR(512)'; END $$;

ALTER TABLE agent_prompts ALTER COLUMN user_id TYPE VARCHAR(512);
ALTER TABLE agent_prompts ALTER COLUMN resolved_by TYPE VARCHAR(512);
