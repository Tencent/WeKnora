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

// A stale success must never mask a fresh failure: the newest scheduled
// attempt is the only valid anchor. This is the regression that turned a 48h
// interval into a 10-minute retry loop.
func TestBackupDueIgnoresOlderSuccessWhenLatestAttemptFailed(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	cfg := types.BackupConfig{Mode: "interval", IntervalHours: 48}
	failedAt := now.Add(-10 * time.Minute)
	latest := &types.DatabaseBackupRun{
		Status: types.BackupStatusFailed, StartedAt: failedAt.Add(-2 * time.Minute), FinishedAt: &failedAt,
	}
	require.False(t, backupDue(cfg, latest, now))
}

func TestBackupDueDailyUsesAttemptAnchor(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	cfg := types.BackupConfig{Mode: "daily", DailyTime: "02:00"}

	// Failed today after the target time: retry belongs to tomorrow, not the
	// next 10-minute tick.
	today := time.Date(2026, 12, 3, 2, 5, 0, 0, time.UTC)
	require.False(t, backupDue(cfg, &types.DatabaseBackupRun{
		Status: types.BackupStatusFailed, StartedAt: today.Add(-2 * time.Minute), FinishedAt: &today,
	}, now))

	// Yesterday's attempt no longer blocks today's window.
	yesterday := time.Date(2026, 12, 2, 2, 5, 0, 0, time.UTC)
	require.True(t, backupDue(cfg, &types.DatabaseBackupRun{
		Status: types.BackupStatusFailed, StartedAt: yesterday.Add(-2 * time.Minute), FinishedAt: &yesterday,
	}, now))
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

// preReleaseSettings only answers the pre-release keys and the scheduled
// max_keep fallback; everything else returns the registry default.
type preReleaseSettings struct {
	interfaces.SystemSettingService
	enabled bool
	target  string
	keep    int64
	baseMax int64
}

func (p preReleaseSettings) GetBool(_ context.Context, key, _ string, def bool) bool {
	if key == backupKeyPreReleaseEnabled {
		return p.enabled
	}
	return def
}

func (p preReleaseSettings) GetInt(_ context.Context, key, _ string, def int64) int64 {
	switch key {
	case backupKeyPreReleaseMaxKeep:
		return p.keep
	case backupKeyMaxKeep:
		return p.baseMax
	}
	return def
}

func (p preReleaseSettings) GetString(_ context.Context, key, _ string, def string) string {
	if key == backupKeyPreReleaseTarget {
		return p.target
	}
	return def
}

func TestLoadPreReleaseConfigFallsBackToScheduled(t *testing.T) {
	svc := NewDatabaseBackupService(nil, preReleaseSettings{enabled: true, baseMax: 9}, nil)
	cfg := svc.LoadPreReleaseConfig(context.Background())
	require.True(t, cfg.Enabled)
	require.Equal(t, types.BackupTargetLocal, cfg.Target)
	require.EqualValues(t, 9, cfg.MaxKeep)
}

func TestLoadPreReleaseConfigHonoursExplicitValues(t *testing.T) {
	svc := NewDatabaseBackupService(nil,
		preReleaseSettings{enabled: false, target: types.BackupTargetMinIO, keep: 3, baseMax: 9}, nil)
	cfg := svc.LoadPreReleaseConfig(context.Background())
	require.False(t, cfg.Enabled)
	require.Equal(t, types.BackupTargetMinIO, cfg.Target)
	require.EqualValues(t, 3, cfg.MaxKeep)
}

func TestIsPreReleaseName(t *testing.T) {
	cases := map[string]bool{
		"weknora-pre-abc1234-20261204-101500.dump": true,
		"weknora-pre-20261204-101500.dump":         true,
		"weknora-scheduled-20261204-101500.dump":   false,
		"weknora-manual-20261204-101500.dump":      false,
		"weknora-restore-20261204-101500.dump":     false,
	}
	for name, want := range cases {
		require.Equal(t, want, isPreReleaseName(name), name)
	}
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
