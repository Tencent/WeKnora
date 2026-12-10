package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWikiBudgetSurvivesWorkerLossAndLockDeferral(t *testing.T) {
	forWikiProgressDialects(t, func(t *testing.T, db *gorm.DB) {
		ctx := context.Background()
		c := seedWikiProgressClaim(t, db, "doc")
		saveWikiProgressPlan(t, db, c, "entity/a")
		repo := wikiProgressRepo(t, db)
		reclaim := func() {
			old := c
			rows, err := NewTaskPendingOpsRepository(
				db,
			).ClaimBatch(ctx, types.TypeWikiIngest, types.TaskScopeKnowledgeBase, "kb", 1, time.Now().Add(time.Hour))
			require.NoError(t, err)
			require.Len(t, rows, 1)
			c.Epoch = rows[0].ClaimEpoch
			require.Greater(t, c.Epoch, old.Epoch)
			_, err = repo.LoadWikiPageReceipt(ctx, old, "entity/a")
			require.ErrorIs(t, err, types.ErrWikiProgressClaimLost)
			receipt, err := repo.LoadWikiPageReceipt(ctx, c, "entity/a")
			require.NoError(t, err)
			require.Equal(t, "entity/a", receipt.Slug)
			require.ErrorIs(
				t,
				repo.ReserveWikiPage(ctx, wikiProgressCommit(old, "entity/a"), 3, false),
				types.ErrWikiProgressClaimLost,
			)
		}
		for i := range 3 {
			count, allowed, err := repo.ReserveWikiAttempt(ctx, c, 3)
			require.NoError(t, err)
			require.True(t, allowed)
			require.Equal(t, 1, count)
			deferred, err := repo.DeferWikiLock(ctx, c, 2)
			require.NoError(t, err)
			require.Equal(t, i < 2, deferred)
			if deferred {
				reclaim()
			}
		}
		for i := range 3 {
			if i > 0 {
				reclaim()
				count, allowed, err := repo.ReserveWikiAttempt(ctx, c, 3)
				require.NoError(t, err)
				require.True(t, allowed)
				require.Equal(t, i+1, count)
			}
			require.NoError(t, repo.ReserveWikiPage(ctx, wikiProgressCommit(c, "entity/a"), 3, false))
		}
		reclaim()
		_, allowed, err := repo.ReserveWikiAttempt(ctx, c, 3)
		require.NoError(t, err)
		require.False(t, allowed)
		require.ErrorIs(
			t,
			repo.ReserveWikiPage(ctx, wikiProgressCommit(c, "entity/a"), 3, false),
			types.ErrWikiPageBudget,
		)
	})
}
