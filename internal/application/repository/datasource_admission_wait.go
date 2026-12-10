package repository

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// RecordAutomaticAdmissionWait changes diagnostics only until the bounded wait
// expires. It cannot claim an execution, advance a cursor, or overwrite a live
// or newer generation. Lock ordering matches normal claims and publications.
func (r *SyncLogRepository) RecordAutomaticAdmissionWait(
	ctx context.Context, observed *types.SyncLog, message string, terminal bool,
) (bool, error) {
	written := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		ds, err := lockSyncDataSource(tx, observed.DataSourceID, observed.TenantID)
		if err != nil {
			return err
		}
		if ds.Status == types.DataSourceStatusPaused || ds.DeletedAt.Valid {
			return nil
		}
		values := map[string]any{"error_message": message, "updated_at": time.Now().UTC()}
		if terminal {
			values["status"], values["finished_at"] = types.SyncLogStatusFailed, time.Now().UTC()
		}
		result := tx.Model(&types.SyncLog{}).Where(
			"id=? AND data_source_id=? AND tenant_id=? AND status=? "+
				"AND execution_claimed=false AND execution_generation=?",
			observed.ID, observed.DataSourceID, observed.TenantID,
			types.SyncLogStatusRunning, observed.ExecutionGeneration,
		).Updates(values)
		if result.Error != nil || result.RowsAffected != 1 {
			return result.Error
		}
		written = true
		if terminal {
			if err := auditDataSourceStatus(tx, ds, ds.Status, types.DataSourceStatusError,
				"admission_wait_exhausted", "SyncLogRepository.RecordAutomaticAdmissionWait"); err != nil {
				return err
			}
			return tx.Model(&types.DataSource{}).Where("id=? AND tenant_id=?", ds.ID, ds.TenantID).
				Updates(map[string]any{"status": types.DataSourceStatusError, "error_message": message}).Error
		}
		return nil
	})
	return written && err == nil, err
}
