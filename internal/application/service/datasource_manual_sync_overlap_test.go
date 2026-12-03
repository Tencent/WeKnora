package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type overlapSyncLogRepo struct {
	processSyncSyncLogRepo
	running bool
}

func (r *overlapSyncLogRepo) HasRunningSync(context.Context, string) (bool, error) {
	return r.running, nil
}

// Two overlapping rounds race the same items; the loser surfaces a bogus
// "source created concurrently" ingest failure and burns retry budget.
// ManualSync must reject a trigger while a round is still running, matching
// the scheduler's existing overlap rule.
func TestManualSyncRejectsOverlapWithRunningRound(t *testing.T) {
	ds := &types.DataSource{
		ID: "ds-1", TenantID: 1, KnowledgeBaseID: "kb-1",
		Type: types.ConnectorTypeGitLab, Status: types.DataSourceStatusActive,
	}
	repo := &overlapSyncLogRepo{
		processSyncSyncLogRepo: processSyncSyncLogRepo{logs: map[string]*types.SyncLog{}},
		running:                true,
	}
	svc := &DataSourceService{
		dsRepo:      newKBDeleteDSRepo(ds.KnowledgeBaseID, ds),
		syncLogRepo: repo,
	}
	_, err := svc.ManualSync(context.Background(), ds.ID)
	require.ErrorIs(t, err, datasource.ErrSyncAlreadyRunning)
	require.Empty(t, repo.logs, "no sync log may be created for a rejected trigger")
}
