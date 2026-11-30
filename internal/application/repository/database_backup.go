package repository

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// DatabaseBackupRepository persists backup/restore run history
// (migration 000138). The dump files themselves are owned by the host
// release-agent; this table only records what happened.
type DatabaseBackupRepository struct {
	db *gorm.DB
}

func NewDatabaseBackupRepository(db *gorm.DB) *DatabaseBackupRepository {
	return &DatabaseBackupRepository{db: db}
}

func (r *DatabaseBackupRepository) Create(ctx context.Context, run *types.DatabaseBackupRun) error {
	return r.db.WithContext(ctx).Create(run).Error
}

func (r *DatabaseBackupRepository) Finish(
	ctx context.Context,
	id uint64,
	status string,
	sizeBytes int64,
	errMsg string,
	finishedAt time.Time,
) error {
	updates := map[string]any{
		"status":      status,
		"size_bytes":  sizeBytes,
		"error":       errMsg,
		"finished_at": finishedAt,
	}
	return r.db.WithContext(ctx).
		Model(&types.DatabaseBackupRun{}).
		Where("id = ?", id).
		Updates(updates).Error
}

func (r *DatabaseBackupRepository) SetFilename(ctx context.Context, id uint64, filename string) error {
	return r.db.WithContext(ctx).
		Model(&types.DatabaseBackupRun{}).
		Where("id = ?", id).
		Update("filename", filename).Error
}

func (r *DatabaseBackupRepository) SetStorage(
	ctx context.Context,
	id uint64,
	storage, objectKey, bucket string,
) error {
	return r.db.WithContext(ctx).
		Model(&types.DatabaseBackupRun{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"storage":    storage,
			"object_key": objectKey,
			"bucket":     bucket,
		}).Error
}

// GetByFilename returns the newest run for a dump file, used to resolve the
// object key before deleting/restoring from MinIO.
func (r *DatabaseBackupRepository) GetByFilename(
	ctx context.Context,
	filename string,
) (*types.DatabaseBackupRun, error) {
	var row types.DatabaseBackupRun
	err := r.db.WithContext(ctx).
		Where("filename = ?", filename).
		Order("started_at DESC, id DESC").
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func (r *DatabaseBackupRepository) List(ctx context.Context, limit int) ([]*types.DatabaseBackupRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var rows []*types.DatabaseBackupRun
	err := r.db.WithContext(ctx).
		Order("started_at DESC, id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

func (r *DatabaseBackupRepository) DeleteByFilename(ctx context.Context, filename string) error {
	return r.db.WithContext(ctx).
		Where("filename = ?", filename).
		Delete(&types.DatabaseBackupRun{}).Error
}

// LatestScheduledSuccess returns the most recent successful scheduled backup.
// Interval/daily scheduling is anchored on this row, so a manual backup never
// shifts the schedule.
func (r *DatabaseBackupRepository) LatestScheduledSuccess(
	ctx context.Context,
) (*types.DatabaseBackupRun, error) {
	var row types.DatabaseBackupRun
	err := r.db.WithContext(ctx).
		Where("trigger_type = ? AND status = ?", types.BackupTriggerScheduled, types.BackupStatusSuccess).
		Order("started_at DESC, id DESC").
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// LatestScheduled returns the newest scheduled run in any state. The scheduler
// uses it to avoid retrying a failed backup every minute and to skip while one
// is still marked running.
func (r *DatabaseBackupRepository) LatestScheduled(ctx context.Context) (*types.DatabaseBackupRun, error) {
	var row types.DatabaseBackupRun
	err := r.db.WithContext(ctx).
		Where("trigger_type = ?", types.BackupTriggerScheduled).
		Order("started_at DESC, id DESC").
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// LatestRunningRestore returns the newest restore run still marked running.
func (r *DatabaseBackupRepository) LatestRunningRestore(
	ctx context.Context,
) (*types.DatabaseBackupRun, error) {
	var row types.DatabaseBackupRun
	err := r.db.WithContext(ctx).
		Where("trigger_type = ? AND status = ?", types.BackupTriggerRestore, types.BackupStatusRunning).
		Order("started_at DESC, id DESC").
		First(&row).Error
	if err == gorm.ErrRecordNotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}
