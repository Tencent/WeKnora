package service

import (
	"context"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestBackupDueIntervalUsesAttemptAnchor(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cfg := types.BackupConfig{Mode: "interval", IntervalHours: 48}
	require.True(t, backupDue(cfg, nil, now))
	for _, status := range []string{types.BackupStatusSuccess, types.BackupStatusFailed, types.BackupStatusRunning} {
		t.Run(status, func(t *testing.T) {
			finished := now.Add(-47 * time.Hour)
			run := &types.DatabaseBackupRun{Status: status, StartedAt: finished.Add(-time.Minute), FinishedAt: &finished}
			require.False(t, backupDue(cfg, run, now))
			require.True(t, backupDue(cfg, run, finished.Add(48*time.Hour)))
		})
	}
}

type backupScheduleSettings struct {
	interfaces.SystemSettingService
}

func (backupScheduleSettings) GetBool(_ context.Context, key, _ string, def bool) bool {
	if key == backupKeyEnabled {
		return true
	}
	return def
}
func (backupScheduleSettings) GetInt(_ context.Context, key, _ string, def int64) int64 {
	if key == backupKeyIntervalHours {
		return 48
	}
	return def
}
func (backupScheduleSettings) GetString(_ context.Context, key, _ string, def string) string {
	if key == backupKeyScheduleMode {
		return "interval"
	}
	return def
}

func TestScheduledTickDoesNotRepeatFailedAttemptWithinInterval(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.DatabaseBackupRun{}))
	finished := time.Now().Add(-11 * time.Minute)
	require.NoError(t, db.Create(&types.DatabaseBackupRun{TriggerType: types.BackupTriggerScheduled, Status: types.BackupStatusFailed, StartedAt: finished, FinishedAt: &finished}).Error)
	svc := NewDatabaseBackupService(repository.NewDatabaseBackupRepository(db), backupScheduleSettings{}, db)
	svc.scheduledTick(context.Background())
	var count int64
	require.NoError(t, db.Model(&types.DatabaseBackupRun{}).Count(&count).Error)
	require.EqualValues(t, 1, count)
}
