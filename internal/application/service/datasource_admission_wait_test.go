package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/feishusynccontrol"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

func TestAutomaticAdmissionWaitRetainsIntentAndExpiresWithoutExecution(t *testing.T) {
	db := syncdb.Open(t, "sqlite")
	syncdb.LiveParent(t, db, 1, "kb")
	ds := &types.DataSource{
		ID: uuid.NewString(), TenantID: 1, KnowledgeBaseID: "kb", Type: "feishu",
		Status: types.DataSourceStatusActive, LastSyncCursor: types.JSON(`{"original":"checkpoint"}`),
	}
	require.NoError(t, db.Create(ds).Error)
	log := &types.SyncLog{ID: uuid.NewString(), DataSourceID: ds.ID, TenantID: 1, Status: types.SyncLogStatusRunning}
	require.NoError(t, db.Create(log).Error)
	svc := &DataSourceService{syncLogRepo: repository.NewSyncLogRepository(db)}
	payload := types.DataSourceSyncPayload{DataSourceID: ds.ID, SyncLogID: log.ID, TenantID: 1}
	err := svc.waitAutomaticSourceAdmission(context.Background(), payload, feishusynccontrol.ErrNotReady)
	var wait *feishusynccontrol.AutomaticSourceWait
	require.ErrorAs(t, err, &wait)
	var stored types.SyncLog
	require.NoError(t, db.First(&stored, "id=?", log.ID).Error)
	require.Equal(t, types.SyncLogStatusRunning, stored.Status)
	require.Zero(t, stored.ExecutionGeneration)
	require.False(t, stored.ExecutionClaimed)
	require.Contains(t, stored.ErrorMessage, "business retry budget preserved")
	require.NoError(t, db.Model(log).Update("started_at", time.Now().Add(-25*time.Hour)).Error)
	err = svc.waitAutomaticSourceAdmission(context.Background(), payload, feishusynccontrol.ErrNotReady)
	require.ErrorIs(t, err, asynq.SkipRetry)
	require.False(t, errors.As(err, &wait))
	require.NoError(t, db.First(&stored, "id=?", log.ID).Error)
	require.Equal(t, types.SyncLogStatusFailed, stored.Status)
	require.Contains(t, stored.ErrorMessage, "bounded 24h wait")
	require.Zero(t, stored.ExecutionGeneration)
	require.NoError(t, db.First(ds, "id=?", ds.ID).Error)
	require.JSONEq(t, `{"original":"checkpoint"}`, string(ds.LastSyncCursor))
}
