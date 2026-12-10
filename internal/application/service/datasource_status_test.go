package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type statusRaceRepository struct {
	interfaces.DataSourceRepository
	afterRead func(*types.DataSource)
}

func (r *statusRaceRepository) FindByID(ctx context.Context, id string) (*types.DataSource, error) {
	ds, err := r.DataSourceRepository.FindByID(ctx, id)
	if err == nil && r.afterRead != nil {
		r.afterRead(ds)
	}
	return ds, err
}
func (r *statusRaceRepository) Update(context.Context, *types.DataSource) error {
	return errors.New("pause/resume must never write a whole source snapshot")
}

func TestDataSourceStatusServicePreservesWorkerWrites(t *testing.T) {
	f := newSQLiteDataSourceDeleteFixture(t)
	sqlDB, closeErr := f.db.DB()
	require.NoError(t, closeErr)
	t.Cleanup(func() { _ = sqlDB.Close() })
	ctx := context.Background()
	r := &statusRaceRepository{DataSourceRepository: f.dsRepo}
	svc := &DataSourceService{dsRepo: r, scheduler: f.scheduler}
	for i := 0; i < 4; i++ {
		r.afterRead = func(stale *types.DataSource) {
			// Force a worker checkpoint after the admin read and before its write.
			worker := *stale
			worker.LastSyncCursor = types.JSON(`{"checkpoint":"new"}`)
			worker.LastSyncResult = types.JSON(`{"published":9}`)
			worker.ErrorMessage = "worker result"
			done := make(chan error, 1)
			go func() { done <- f.dsRepo.UpdateSyncState(ctx, &worker) }()
			require.NoError(t, <-done)
		}
		require.NoError(t, svc.PauseDataSource(ctx, f.ds.ID))
		require.NoError(t, svc.ResumeDataSource(ctx, f.ds.ID))
		saved, err := f.dsRepo.FindByID(ctx, f.ds.ID)
		require.NoError(t, err)
		require.JSONEq(t, `{"checkpoint":"new"}`, string(saved.LastSyncCursor))
		require.JSONEq(t, `{"published":9}`, string(saved.LastSyncResult))
		require.Equal(t, "worker result", saved.ErrorMessage)
		require.Equal(t, types.DataSourceStatusActive, saved.Status)
		require.Equal(t, 1, f.scheduler.EntryCount())
	}
}
