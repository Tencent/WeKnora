package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDataSourceStatusPreservesConcurrentWorkerCheckpoint(t *testing.T) {
	for _, workerFirst := range []bool{false, true} {
		t.Run(map[bool]string{true: "worker-first", false: "pause-first"}[workerFirst], func(t *testing.T) {
			db := setupDataSourceRepoTestDB(t)
			repo := NewDataSourceRepository(db)
			ctx := context.Background()
			ds := &types.DataSource{ID: "status-race", TenantID: 1, KnowledgeBaseID: "kb", Name: "unchanged", Status: types.DataSourceStatusActive,
				Config: types.JSON(`{"secret":"unchanged"}`), SyncSchedule: "0 0 2 * * *", SyncDeletions: true}
			require.NoError(t, repo.Create(ctx, ds))
			for i := 0; i < 10; i++ {
				worker, err := repo.FindByID(ctx, ds.ID)
				require.NoError(t, err)
				now := time.Now().UTC()
				worker.LastSyncAt = &now
				worker.LastSyncCursor = types.JSON(`{"cursor":"latest"}`)
				worker.LastSyncResult = types.JSON(`{"published":4}`)
				worker.ErrorMessage = "latest result"
				worker.Status = types.DataSourceStatusError
				// A worker holding a pre-pause snapshot completes in either order.
				if workerFirst {
					require.NoError(t, repo.UpdateSyncState(ctx, worker))
				}
				require.NoError(t, repo.UpdateStatus(ctx, ds.ID, types.DataSourceStatusPaused))
				if !workerFirst {
					require.NoError(t, repo.UpdateSyncState(ctx, worker))
				}
				saved, err := repo.FindByID(ctx, ds.ID)
				require.NoError(t, err)
				require.Equal(t, types.DataSourceStatusPaused, saved.Status)
				require.NoError(t, repo.UpdateStatus(ctx, ds.ID, types.DataSourceStatusActive))
				saved, err = repo.FindByID(ctx, ds.ID)
				require.NoError(t, err)
				require.Equal(t, types.DataSourceStatusActive, saved.Status)
				require.JSONEq(t, string(worker.LastSyncCursor), string(saved.LastSyncCursor))
				require.JSONEq(t, string(worker.LastSyncResult), string(saved.LastSyncResult))
				require.WithinDuration(t, now, *saved.LastSyncAt, time.Millisecond)
				require.Equal(t, worker.ErrorMessage, saved.ErrorMessage)
				require.Equal(t, ds.Config, saved.Config)
				require.Equal(t, ds.Name, saved.Name)
				require.Equal(t, ds.SyncSchedule, saved.SyncSchedule)
				require.True(t, saved.SyncDeletions)
				// A worker that read paused before resume must not re-pause it.
				worker.Status = types.DataSourceStatusPaused
				require.NoError(t, repo.UpdateSyncState(ctx, worker))
				saved, err = repo.FindByID(ctx, ds.ID)
				require.NoError(t, err)
				require.Equal(t, types.DataSourceStatusActive, saved.Status)
			}
		})
	}
}
