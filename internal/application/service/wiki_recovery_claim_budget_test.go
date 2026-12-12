package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/physicalcall"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestWikiInputTracePostgresRecoveryPlanCannotEscapeOrdinaryClaims(t *testing.T) {
	if os.Getenv("WIKI_HISTORY_POSTGRES_DSN") == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	f := wikiPendingRegenerationFixture(t)
	f.PreparePublished(t)
	require.NoError(t, f.DB.Exec("UPDATE chunks SET content=? WHERE knowledge_id='public-two-doc'",
		strings.Repeat("Synthetic evidence for the bounded source claim test. ", 20)).Error)
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET parse_status='finalizing',pending_subtasks_count=1 "+
		"WHERE id='public-two-doc'").Error)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	pageRepo := repository.NewWikiPageRepository(f.DB)
	work, _, err := repository.BeginWikiDocumentRefreshGeneration(ctx, pageRepo, "public-two")
	require.NoError(t, err)
	audit, err := repository.AuditWikiRecovery(ctx, f.DB, 1, "public-two")
	require.NoError(t, err)
	original := &types.TaskPendingOp{
		TenantID: 1, TaskType: types.TypeWikiIngest, Scope: "knowledge_base",
		ScopeID: "public-two", DedupKey: "public-two-doc", Op: "ingest",
		Payload: json.RawMessage(`{"knowledge_id":"public-two-doc","attempt":1,"op":"ingest"}`),
	}
	require.NoError(t, f.DB.Create(original).Error)
	other := &types.TaskPendingOp{
		TenantID: 1, TaskType: types.TypeWikiIngest, Scope: "knowledge_base",
		ScopeID: "public-two", DedupKey: "other-doc", Op: "ingest", Payload: json.RawMessage(`{"attempt":1}`),
	}
	require.NoError(t, f.DB.Create(other).Error)
	parked := *original
	parked.ID, parked.Scope, parked.FailCount = 0, "wiki_skipped_ops", 2
	require.NoError(t, f.DB.Create(&parked).Error)
	plan := repository.WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), KnowledgeID: original.DedupKey,
		OperationID: original.ID, Attempt: 1, SourceVersion: audit.SourceVersion[original.DedupKey], MaxModelCalls: 0,
	}
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	require.NoError(t, f.DB.Create(&types.TaskPendingOp{
		TenantID: 1, Scope: "wiki_source_recovery_plan",
		ScopeID: "public-two", TaskType: "wiki:source_recovery", Op: "planned", DedupKey: plan.PlanID, Payload: raw,
	}).Error)
	queue := repository.NewTaskPendingOpsRepository(f.DB)
	stale := time.Now().Add(-time.Hour)
	n, err := queue.(interfaces.TaskPendingOpsClaimableCounter).ClaimableCount(
		ctx, types.TypeWikiIngest, "knowledge_base", "public-two", stale,
	)
	require.NoError(t, err)
	require.EqualValues(t, 1, n, "ordinary scheduling must exclude the operator-reserved source")
	peek, err := queue.PeekBatch(ctx, types.TypeWikiIngest, "knowledge_base", "public-two", 10)
	require.NoError(t, err)
	require.Len(t, peek, 1)
	require.Equal(t, other.ID, peek[0].ID)
	rows, err := queue.ClaimBatch(ctx, types.TypeWikiIngest, "knowledge_base", "public-two", 1, stale)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, other.ID, rows[0].ID, "unrelated ordinary work must continue")
	rows, err = queue.(interfaces.TaskPendingOpsKnowledgeClaimer).ClaimKnowledge(
		ctx, types.TypeWikiIngest, "knowledge_base", "public-two", original.DedupKey, stale,
	)
	require.NoError(t, err)
	require.Empty(t, rows, "a selected ordinary trigger must not bypass the plan either")
	claimer := queue.(interfaces.TaskPendingOpsWikiRecoveryClaimer)
	for _, wrong := range []string{strings.Repeat("b", 64), ""} {
		rows, err = claimer.ClaimWikiSourceRecovery(ctx, "public-two", original.DedupKey, wrong, stale)
		if wrong == "" {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.Empty(t, rows)
	}
	_, err = claimer.ClaimWikiSourceRecovery(context.Background(), "public-two", original.DedupKey, plan.PlanID, stale)
	require.Error(t, err, "the dedicated claim requires its actual tenant context")
	retract := &types.TaskPendingOp{
		TenantID: 1, TaskType: types.TypeWikiIngest, Scope: "knowledge_base",
		ScopeID: "public-two", DedupKey: original.DedupKey, Op: "retract",
		Payload: json.RawMessage(`{"knowledge_id":"public-two-doc","attempt":1,"op":"retract"}`),
	}
	require.NoError(t, f.DB.Create(retract).Error)
	rows, err = queue.ClaimBatch(ctx, types.TypeWikiIngest, "knowledge_base", "public-two", 1, stale)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, retract.ID, rows[0].ID, "a reserved ingest must not prevent legitimate retraction")
	ownedRetract := types.WithWikiClaimOwner(ctx, 1, "public-two", map[int64]time.Time{
		retract.ID: *rows[0].ClaimedAt,
	})
	rows, err = claimer.ClaimWikiSourceRecovery(ctx, "public-two", original.DedupKey, plan.PlanID, stale)
	require.NoError(t, err)
	require.Empty(t, rows, "the source's fresh retract claim excludes concurrent recovery")
	require.NoError(t, queue.DeleteByIDs(ownedRetract, []int64{retract.ID}))
	s := &wikiIngestService{pendingRepo: queue}
	ops, ids, owners, err := s.claimWikiRecoveryWithOwnership(ctx, "public-two", original.DedupKey, plan.PlanID)
	require.NoError(t, err)
	require.Len(t, ops, 1)
	require.Equal(t, original.ID, ops[0].dbID)
	require.Equal(t, []int64{original.ID}, ids)
	require.Contains(t, owners, original.ID)
	active, err := repository.ActivateWikiSourceRecovery(work, pageRepo, plan.PlanID, plan.KnowledgeID, original.ID)
	require.NoError(t, err)
	metadata := physicalcall.Metadata{TenantID: 1, KnowledgeBaseID: "public-two", ModelID: "synthetic"}
	physicalcall.ApplySourceRecovery(active, &metadata)
	err = repository.NewPhysicalModelRecorder(f.DB).Start(active, physicalcall.Started{
		PhysicalCallID: strings.Repeat("d", 32), Metadata: metadata, StartedAt: time.Now(),
	})
	require.ErrorIs(t, err, physicalcall.ErrRecoveryBudgetExhausted)
	release := types.WithWikiClaimOwner(ctx, 1, "public-two", owners)
	require.NoError(t, queue.ReleaseByIDs(release, ids))
	rows, err = queue.ClaimBatch(ctx, types.TypeWikiIngest, "knowledge_base", "public-two", 1, stale)
	require.NoError(t, err)
	require.Empty(t, rows, "budget-deferred original work stays reserved after release/restart")
	var unchanged types.TaskPendingOp
	require.NoError(t, f.DB.First(&unchanged, original.ID).Error)
	require.Equal(t, original.Payload, unchanged.Payload)
	require.Equal(t, original.FailCount, unchanged.FailCount)
	require.Nil(t, unchanged.ClaimedAt)
	unchanged = types.TaskPendingOp{}
	require.NoError(t, f.DB.First(&unchanged, parked.ID).Error)
	require.Equal(t, "wiki_skipped_ops", unchanged.Scope)
	require.EqualValues(t, 2, unchanged.FailCount)
	var count int64
	require.NoError(t, f.DB.Table("physical_model_calls").Count(&count).Error)
	require.Zero(t, count)
	var state struct {
		ParseStatus          string
		PendingSubtasksCount int
	}
	require.NoError(t, f.DB.Table("knowledges").Select("parse_status,pending_subtasks_count").
		Where("id=?", original.DedupKey).Take(&state).Error)
	require.Equal(t, "finalizing", state.ParseStatus)
	require.EqualValues(t, 1, state.PendingSubtasksCount)
	// A later, genuinely different source attempt is not reserved by this plan.
	require.NoError(t, f.DB.Exec("UPDATE task_pending_ops SET payload=jsonb_set(payload,'{attempt}','2') WHERE id=?",
		original.ID).Error)
	rows, err = queue.ClaimBatch(ctx, types.TypeWikiIngest, "knowledge_base", "public-two", 1, stale)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, original.ID, rows[0].ID)
}
