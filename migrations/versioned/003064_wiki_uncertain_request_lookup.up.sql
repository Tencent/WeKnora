-- Exact semantic-input lookup must not detoast every historical request on
-- each model admission. Source/page authority is still verified separately.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_physical_model_calls_wiki_inputs
    ON physical_model_calls (tenant_id, model_id, (metadata->>'knowledge_base_id'),
                            (metadata->>'context_hash'), (metadata->>'prompt_hash'))
    WHERE metadata->>'context_hash' IS NOT NULL AND metadata->>'prompt_hash' IS NOT NULL;
