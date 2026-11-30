-- Exact-input admission is independent of changing task/event/page IDs.
-- Keep lookups bounded as the physical ledger grows. No historical row edits.
CREATE INDEX IF NOT EXISTS idx_physical_model_calls_replay
 ON physical_model_calls (tenant_id, (metadata->>'replay_key'));
