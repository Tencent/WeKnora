package repository

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newStatusAuditPostgres(t *testing.T) (*gorm.DB, interfaces.DataSourceRepository, *types.DataSource) {
	t.Helper()
	db := syncdb.Open(t, "postgres")
	require.NoError(t, db.AutoMigrate(&types.AuditLog{}))
	source := &types.DataSource{
		ID: "status-audit", TenantID: 1, KnowledgeBaseID: "kb-status", Type: "gitlab",
		Status: types.DataSourceStatusActive, Config: types.JSON(`{"synthetic":"unchanged"}`),
		LastSyncCursor: types.JSON(`{"cursor":"original"}`), SyncSchedule: "0 0 2 * * *",
	}
	require.NoError(t, db.Create(source).Error)
	return db, NewDataSourceRepository(db), source
}

func TestDataSourceStatusAuditPostgres(t *testing.T) {
	db, repo, source := newStatusAuditPostgres(t)
	ctx := types.WithSyncExecution(context.Background(), types.SyncExecution{
		DataSourceID: source.ID, TenantID: source.TenantID, SyncLogID: "synthetic-run", Generation: 3,
	})
	worker := *source
	worker.Status = types.DataSourceStatusError
	worker.LastSyncCursor = types.JSON(`{"cursor":"latest"}`)
	require.NoError(t, repo.UpdateSyncState(ctx, &worker))
	require.NoError(t, repo.UpdateStatus(context.Background(), source.ID, types.DataSourceStatusPaused))
	// A pre-pause worker must neither revoke the pause nor invent an error transition.
	require.NoError(t, repo.UpdateSyncState(ctx, &worker))
	require.NoError(t, repo.UpdateStatus(context.Background(), source.ID, types.DataSourceStatusPaused))
	require.NoError(t, repo.UpdateStatus(context.Background(), source.ID, types.DataSourceStatusActive))
	worker.Status = types.DataSourceStatusPaused
	require.NoError(t, repo.UpdateSyncState(ctx, &worker))
	var events []types.AuditLog
	require.NoError(t, db.Order("created_at,id").Find(&events).Error)
	require.Len(t, events, 3)
	for i, expected := range [][3]string{
		{"active", "error", "DataSourceRepository.UpdateSyncState"},
		{"error", "paused", "DataSourceRepository.UpdateStatus"},
		{"paused", "active", "DataSourceRepository.UpdateStatus"},
	} {
		var details map[string]any
		require.NoError(t, json.Unmarshal(events[i].Details, &details))
		require.Equal(t, expected[0], details["old"])
		require.Equal(t, expected[1], details["new"])
		require.Equal(t, expected[2], details["writer"])
		require.NotEmpty(t, details["reason"])
		require.Equal(t, source.TenantID, events[i].TenantID)
		require.Equal(t, source.KnowledgeBaseID, events[i].ScopeID)
		require.Equal(t, source.ID, events[i].TargetID)
		if i == 0 {
			require.Equal(t, "synthetic-run", details["sync_log_id"])
			require.Equal(t, float64(3), details["execution_generation"])
		} else {
			require.Empty(t, details["sync_log_id"])
			require.Equal(t, float64(0), details["execution_generation"])
		}
	}
	saved, err := repo.FindByID(context.Background(), source.ID)
	require.NoError(t, err)
	require.Equal(t, types.DataSourceStatusActive, saved.Status)
	require.JSONEq(t, string(worker.LastSyncCursor), string(saved.LastSyncCursor))
	require.JSONEq(t, string(source.Config), string(saved.Config))
	require.Equal(t, source.SyncSchedule, saved.SyncSchedule)
}

func TestDataSourceStatusAuditFailureRollsBackPostgres(t *testing.T) {
	for _, writer := range []string{"control", "legacy-sync"} {
		t.Run(writer, func(t *testing.T) {
			db, repo, source := newStatusAuditPostgres(t)
			require.NoError(t, db.Exec(`ALTER TABLE audit_logs ADD CONSTRAINT refuse_status_audit
 CHECK (action <> 'datasource.status_changed')`).Error)
			if writer == "control" {
				require.Error(t, repo.UpdateStatus(context.Background(), source.ID, types.DataSourceStatusPaused))
			} else {
				worker := *source
				worker.Status = types.DataSourceStatusError
				worker.LastSyncCursor = types.JSON(`{"cursor":"not-committed"}`)
				require.Error(t, repo.UpdateSyncState(context.Background(), &worker))
			}
			saved, err := repo.FindByID(context.Background(), source.ID)
			require.NoError(t, err)
			require.Equal(t, types.DataSourceStatusActive, saved.Status)
			require.JSONEq(t, string(source.LastSyncCursor), string(saved.LastSyncCursor))
			var count int64
			require.NoError(t, db.Model(&types.AuditLog{}).Count(&count).Error)
			require.Zero(t, count)
		})
	}
}

func TestDataSourceStatusAuditConcurrentCheckpointPostgres(t *testing.T) {
	db, repo, source := newStatusAuditPostgres(t)
	start := make(chan struct{})
	errors := make(chan error, 9)
	var workers sync.WaitGroup
	for i := 0; i < 8; i++ {
		status := types.DataSourceStatusActive
		if i%2 == 0 {
			status = types.DataSourceStatusPaused
		}
		workers.Go(func() {
			<-start
			errors <- repo.UpdateStatus(context.Background(), source.ID, status)
		})
	}
	workers.Go(func() {
		<-start
		worker := *source
		worker.Status = types.DataSourceStatusError
		worker.LastSyncCursor = types.JSON(`{"cursor":"fresh-worker"}`)
		worker.LastSyncResult = types.JSON(`{"accepted":1}`)
		now := time.Now().UTC()
		worker.LastSyncAt = &now
		errors <- repo.UpdateSyncState(context.Background(), &worker)
	})
	close(start)
	workers.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	saved, err := repo.FindByID(context.Background(), source.ID)
	require.NoError(t, err)
	require.JSONEq(t, `{"cursor":"fresh-worker"}`, string(saved.LastSyncCursor))
	require.JSONEq(t, `{"accepted":1}`, string(saved.LastSyncResult))
	require.NotNil(t, saved.LastSyncAt)
	var events []types.AuditLog
	require.NoError(t, db.Order("created_at,id").Find(&events).Error)
	require.NotEmpty(t, events)
	last := types.DataSourceStatusActive
	for _, event := range events {
		var details map[string]any
		require.NoError(t, json.Unmarshal(event.Details, &details))
		require.Equal(t, last, details["old"])
		last = details["new"].(string)
	}
	require.Equal(t, saved.Status, last)
}
