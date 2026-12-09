-- One concurrent statement per migration; the physical ledger remains writable.
-- Historical calls without a recovery plan do not occupy this index.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_physical_model_calls_recovery_plan
    ON physical_model_calls (tenant_id, (metadata->>'recovery_plan_id'), (metadata->>'task_id'))
    WHERE metadata->>'recovery_plan_id' IS NOT NULL;
