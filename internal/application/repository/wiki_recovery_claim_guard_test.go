package repository

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestWikiRecoveryClaimSQLiteBudgetReservation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
	op := &types.TaskPendingOp{
		TenantID: 1, Scope: "knowledge_base", ScopeID: "kb", TaskType: types.TypeWikiIngest,
		DedupKey: "source", Op: "ingest",
	}
	op.Payload = json.RawMessage(`{"op":"ingest","knowledge_id":"source","attempt":1}`)
	require.NoError(t, db.Create(op).Error)
	plan := WikiSourceRecoveryPlan{
		PlanID: strings.Repeat("a", 64), KnowledgeID: "source", OperationID: op.ID,
		Attempt: 1, SourceVersion: strings.Repeat("b", 64), MaxModelCalls: 0,
	}
	raw, err := json.Marshal(plan)
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.TaskPendingOp{
		TenantID: 1, Scope: wikiSourceRecoveryScope, ScopeID: "kb",
		TaskType: "wiki:source_recovery", Op: "planned", DedupKey: plan.PlanID, Payload: raw,
	}).Error)
	queue := NewTaskPendingOpsRepository(db)
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	stale := time.Now().Add(-time.Hour)
	n, err := queue.(interfaces.TaskPendingOpsClaimableCounter).ClaimableCount(
		ctx, types.TypeWikiIngest, "knowledge_base", "kb", stale,
	)
	require.NoError(t, err)
	require.Zero(t, n)
	peek, err := queue.PeekBatch(ctx, types.TypeWikiIngest, "knowledge_base", "kb", 10)
	require.NoError(t, err)
	require.Empty(t, peek)
	rows, err := queue.ClaimBatch(ctx, types.TypeWikiIngest, "knowledge_base", "kb", 1, stale)
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = queue.(interfaces.TaskPendingOpsKnowledgeClaimer).ClaimKnowledge(
		ctx, types.TypeWikiIngest, "knowledge_base", "kb", "source", stale,
	)
	require.NoError(t, err)
	require.Empty(t, rows)
	rows, err = queue.(interfaces.TaskPendingOpsWikiRecoveryClaimer).ClaimWikiSourceRecovery(
		ctx, "kb", "source", plan.PlanID, stale,
	)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, op.ID, rows[0].ID)
	owned := types.WithWikiClaimOwner(ctx, 1, "kb", map[int64]time.Time{op.ID: *rows[0].ClaimedAt})
	require.NoError(t, queue.ReleaseByIDs(owned, []int64{op.ID}))
	var retained types.TaskPendingOp
	require.NoError(t, db.First(&retained, op.ID).Error)
	require.Nil(t, retained.ClaimedAt)
	require.Equal(t, op.Payload, retained.Payload)
	require.Equal(t, op.FailCount, retained.FailCount)
}
