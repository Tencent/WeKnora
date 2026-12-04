package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAutomaticAdmissionWaitDoesNotClaimOrLoseCheckpoint(t *testing.T) {
	db := syncdb.Open(t, "sqlite")
	syncdb.LiveParent(t, db, 1, "kb")
	r := &SyncLogRepository{db: db}
	ds := &types.DataSource{
		ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb", Type: "feishu",
		Status: types.DataSourceStatusActive, LastSyncCursor: types.JSON(`{"checkpoint":"retained"}`),
	}
	require.NoError(t, db.Create(ds).Error)
	log := &types.SyncLog{ID: uuid.NewString(), DataSourceID: ds.ID, TenantID: 1, Status: types.SyncLogStatusRunning}
	require.NoError(t, db.Create(log).Error)
	ctx := context.Background()
	written, err := r.RecordAutomaticAdmissionWait(ctx, log, "waiting for original execution", false)
	require.NoError(t, err)
	require.True(t, written)
	var observed types.SyncLog
	require.NoError(t, db.First(&observed, "id=?", log.ID).Error)
	require.False(t, observed.ExecutionClaimed)
	require.Zero(t, observed.ExecutionGeneration)
	_, claimed, err := r.ClaimExecution(ctx, ds.ID, log.ID, 1)
	require.NoError(t, err)
	require.True(t, claimed, "original intent resumes after admission recovery")
	written, err = r.RecordAutomaticAdmissionWait(ctx, log, "stale waiting delivery", true)
	require.NoError(t, err)
	require.False(t, written, "waiting callback must not finish a newer owner")
	require.NoError(t, db.First(ds, "id=?", ds.ID).Error)
	require.JSONEq(t, `{"checkpoint":"retained"}`, string(ds.LastSyncCursor))
}
