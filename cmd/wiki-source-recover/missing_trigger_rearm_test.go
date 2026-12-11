package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestMissingSourceTriggerCannotChangePlan(t *testing.T) {
	plan := repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), KnowledgeID: "source", Attempt: 1,
		OperationID: 12, SourceVersion: strings.Repeat("b", 64), MaxModelCalls: 2,
	}
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	makePreview := func() *sourcePreview {
		return &sourcePreview{Plan: plan, PriorPlan: &types.TaskPendingOp{
			TenantID: 1, Scope: "wiki_source_recovery_plan",
			ScopeID: "kb", TaskType: "wiki:source_recovery", DedupKey: plan.PlanID, Op: "planned", Payload: raw,
		}}
	}
	require.NoError(t, validateMissingSourcePlan(makePreview(), 1, "kb"))
	for name, mutate := range map[string]func(*sourcePreview){
		"budget_increase": func(p *sourcePreview) { p.Plan.MaxModelCalls++ },
		"budget_decrease": func(p *sourcePreview) { p.Plan.MaxModelCalls-- },
		"source":          func(p *sourcePreview) { p.Plan.KnowledgeID = "other" },
		"attempt":         func(p *sourcePreview) { p.Plan.Attempt++ },
		"operation":       func(p *sourcePreview) { p.Plan.OperationID++ },
		"version":         func(p *sourcePreview) { p.Plan.SourceVersion = strings.Repeat("c", 64) },
		"tenant":          func(p *sourcePreview) { p.PriorPlan.TenantID++ },
		"kb":              func(p *sourcePreview) { p.PriorPlan.ScopeID = "other" },
		"settled":         func(p *sourcePreview) { p.PriorPlan.Op = "ingest_applied" },
		"task_type":       func(p *sourcePreview) { p.PriorPlan.TaskType = "other" },
		"dedup_key":       func(p *sourcePreview) { p.PriorPlan.DedupKey = "other" },
		"no_prior_plan":   func(p *sourcePreview) { p.PriorPlan = nil },
	} {
		t.Run(name, func(t *testing.T) {
			p := makePreview()
			mutate(p)
			require.Error(t, validateMissingSourcePlan(p, 1, "kb"))
		})
	}
	require.Error(t, validateMissingSourcePlan(nil, 1, "kb"))
}

func testMissingSourceTrigger(t *testing.T, db *gorm.DB, audit *repository.WikiRecoveryAudit, reviewed *sourcePreview) {
	t.Helper()
	addr := os.Getenv("WIKI_CHECKPOINT_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires isolated Redis")
	}
	require.True(t, strings.HasPrefix(addr, "127.0.0.1:"))
	rc := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rc.Close() })
	inspector := asynq.NewInspectorFromRedisClient(rc)
	queue := "source-missing-" + uuid.NewString()
	ctx := context.Background()
	id := sourceRecoveryTaskID(reviewed)
	t.Cleanup(func() { _ = inspector.DeleteTask(queue, id) })
	require.Equal(t, 4, reviewed.Plan.MaxModelCalls)
	// An uninspectable/nonexistent queue is not evidence that a task is absent.
	require.Error(t, inspectMissingSourceTrigger(ctx, db, inspector, queue, reviewed, audit.TenantID, audit.KBID))
	anchor := "queue-anchor-" + uuid.NewString()
	client := asynq.NewClientFromRedisClient(rc)
	_, err := client.Enqueue(asynq.NewTask("synthetic:queue-anchor", []byte(`{}`)),
		asynq.Queue(queue), asynq.TaskID(anchor))
	require.NoError(t, err)
	t.Cleanup(func() { _ = inspector.DeleteTask(queue, anchor) })
	require.NoError(t, inspectMissingSourceTrigger(ctx, db, inspector, queue, reviewed, audit.TenantID, audit.KBID))
	stale := *reviewed
	stale.Snapshot = strings.Repeat("0", 64)
	require.Error(t, rearmMissingSourceTrigger(ctx, db, audit, inspector, rc, queue, &stale))
	_, err = inspector.GetTaskInfo(queue, id)
	require.ErrorIs(t, err, asynq.ErrTaskNotFound)

	// Any physical receipt, including one with an unknown dispatch/outcome, blocks replay.
	callID := strings.ReplaceAll(uuid.NewString(), "-", "")
	metadata, err := json.Marshal(map[string]string{"recovery_plan_id": reviewed.Plan.PlanID})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`INSERT INTO physical_model_calls
 (physical_call_id,owner_instance_id,tenant_id,logical_operation_id,model_id,metadata,request_started_at)
 VALUES(?,?,?,?,?,CAST(? AS jsonb),CURRENT_TIMESTAMP)`,
		callID, callID, audit.TenantID, "synthetic-missing-trigger", "fixture", string(metadata)).Error)
	require.Error(t, rearmMissingSourceTrigger(ctx, db, audit, inspector, rc, queue, reviewed))
	require.NoError(t, db.Exec("DELETE FROM physical_model_calls WHERE physical_call_id=?", callID).Error)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	require.Error(t, inspectMissingSourceTrigger(canceled, db, inspector, queue, reviewed, audit.TenantID, audit.KBID))

	// Two operators racing the same reviewed recovery can admit only its one stable ID.
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- rearmMissingSourceTrigger(ctx, db, audit, inspector, rc, queue, reviewed)
		}()
	}
	wg.Wait()
	close(results)
	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
		}
	}
	require.Equal(t, 1, succeeded)
	info, err := inspector.GetTaskInfo(queue, id)
	require.NoError(t, err)
	require.Equal(t, asynq.TaskStatePending, info.State)
	require.Equal(t, 0, info.MaxRetry)
	var payload sourceTrigger
	require.NoError(t, json.Unmarshal(info.Payload, &payload))
	require.Equal(t, reviewed.Plan.PlanID, payload.RecoveryPlanID)
	require.Equal(t, reviewed.Plan.KnowledgeID, payload.KnowledgeID)
	require.Error(t, inspectMissingSourceTrigger(ctx, db, inspector, queue, reviewed, audit.TenantID, audit.KBID))
	current, err := preview(db, audit, reviewed.Plan.KnowledgeID, reviewed.Plan.Attempt, reviewed.Plan.MaxModelCalls)
	require.NoError(t, err)
	require.Equal(t, reviewed.Snapshot, current.Snapshot,
		"queue repair must preserve the source, attempt, budget, pages and original operation")
}
