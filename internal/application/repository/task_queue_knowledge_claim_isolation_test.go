package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testSelectedClaimIsolationAndRecovery(t *testing.T, db *gorm.DB) {
	t.Helper()
	ctx := context.Background()
	repo := NewTaskPendingOpsRepository(db)
	selected := repo.(interfaces.TaskPendingOpsKnowledgeClaimer)
	key := "selected' OR 1=1 --"
	var seeded []*types.TaskPendingOp
	for _, lane := range []struct{ task, scope, id string }{
		{"wiki:ingest", types.TaskScopeKnowledgeBase, "kb"},
		{"wiki:finalize", types.TaskScopeKnowledgeBase, "kb"},
		{"wiki:ingest", "different_scope", "kb"},
		{"wiki:ingest", types.TaskScopeKnowledgeBase, "other-kb"},
	} {
		op := makePendingOp(lane.task, lane.scope, lane.id, "ingest", key, []byte(`{"attempt":3}`))
		op.FailCount = 3
		require.NoError(t, repo.Enqueue(ctx, op))
		seeded = append(seeded, op)
	}
	other := makePendingOp("wiki:ingest", types.TaskScopeKnowledgeBase, "kb", "ingest", "other", nil)
	require.NoError(t, repo.Enqueue(ctx, other))
	stale := time.Now().Add(-time.Hour)
	for _, id := range []string{"", "missing"} {
		rows, err := selected.ClaimKnowledge(ctx, "wiki:ingest", types.TaskScopeKnowledgeBase, "kb", id, stale)
		if id == "" {
			require.Error(t, err)
		} else {
			require.NoError(t, err)
		}
		require.Empty(t, rows)
	}
	rows, err := selected.ClaimKnowledge(ctx, "wiki:ingest", types.TaskScopeKnowledgeBase, "kb", key, stale)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, seeded[0].ID, rows[0].ID)
	for _, op := range append(seeded[1:], other) {
		var stored types.TaskPendingOp
		require.NoError(t, db.First(&stored, op.ID).Error)
		require.Nil(t, stored.ClaimedAt, "other queue lanes and documents must remain unclaimed")
	}
	// Recovery reclaims the same operation without resetting its failure budget
	// or synthesizing another queue entry. Release supports another explicit retry.
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Where("id = ?", seeded[0].ID).
		Update("claimed_at", stale.Add(-time.Minute)).Error)
	for attempt := 0; attempt < 2; attempt++ {
		rows, err = selected.ClaimKnowledge(ctx, "wiki:ingest", types.TaskScopeKnowledgeBase, "kb", key, stale)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, seeded[0].ID, rows[0].ID)
		require.Equal(t, 3, rows[0].FailCount)
		require.JSONEq(t, `{"attempt":3}`, string(rows[0].Payload))
		require.NoError(t, repo.ReleaseByIDs(ctx, []int64{rows[0].ID}))
	}
	var count int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&count).Error)
	require.EqualValues(t, 5, count)
}

func TestClaimKnowledgeSelectionIsolationAndStaleRecovery(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) { testSelectedClaimIsolationAndRecovery(t, setupTaskQueueTestDB(t)) })
	t.Run("postgres", func(t *testing.T) { testSelectedClaimIsolationAndRecovery(t, progressPostgresDB(t)) })
}
