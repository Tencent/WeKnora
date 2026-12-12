package repository

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
)

// A finite operator delivery must not escape its budget through another
// ordinary KB trigger after releasing its original operation. Match the exact
// source, operation and attempt; unrelated work and later attempts stay live.
func wikiRecoveryClaimGuard(ctx context.Context, taskType, scope, plan string) (string, []any, error) {
	if taskType != types.TypeWikiIngest || scope != "knowledge_base" {
		return "1=1", nil, nil
	}
	const match = `SELECT 1 FROM task_pending_ops recovery_plan
 WHERE recovery_plan.tenant_id=task_pending_ops.tenant_id
 AND recovery_plan.scope='wiki_source_recovery_plan' AND recovery_plan.scope_id=task_pending_ops.scope_id
 AND recovery_plan.task_type='wiki:source_recovery' AND recovery_plan.op='planned'
 AND task_pending_ops.op='ingest'
 AND CAST(recovery_plan.payload->>'operation_id' AS TEXT)=CAST(task_pending_ops.id AS TEXT)
 AND recovery_plan.payload->>'knowledge_id'=task_pending_ops.dedup_key
 AND CAST(recovery_plan.payload->>'attempt' AS TEXT)=CAST(task_pending_ops.payload->>'attempt' AS TEXT)`
	if plan == "" {
		return "NOT EXISTS(" + match + ")", nil, nil
	}
	tenant, ok := types.TenantIDFromContext(ctx)
	if !ok || tenant == 0 {
		return "", nil, errors.New("source recovery claim requires its tenant context")
	}
	return "EXISTS(" + match + " AND recovery_plan.dedup_key=? AND recovery_plan.tenant_id=?)",
		[]any{plan, tenant}, nil
}
