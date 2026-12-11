package repository

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// DataSourceRepository provides data access for data sources
type DataSourceRepository struct {
	db *gorm.DB
}

type preservedSourceConfigurationKey struct{}

// Adding or reordering Wiki roots does not invalidate confirmed document
// identities. Still fence the old execution below: retaining its checkpoint
// must never allow an in-flight worker to publish with the previous scope.
// A normally admitted new source can remain unmanaged after its first sync;
// that state does not invalidate its already confirmed database checkpoint.
func preserveExpandedWikiCheckpoint(old, next *types.DataSource) bool {
	if old.Type != next.Type || (old.Type != types.ConnectorTypeFeishu && old.Type != types.ConnectorTypeLark) ||
		old.KnowledgeBaseID != next.KnowledgeBaseID || old.TenantID != next.TenantID ||
		(old.LegacyAccessState != "active" && old.LegacyAccessState != "unmanaged") {
		return false
	}
	a, err := old.ParseConfig()
	if err != nil || a == nil || len(a.ResourceIDs) == 0 {
		return false
	}
	b, err := next.ParseConfig()
	if err != nil || b == nil {
		return false
	}
	roots := make(map[string]bool, len(b.ResourceIDs))
	for _, root := range b.ResourceIDs {
		roots[root] = true
	}
	for _, root := range a.ResourceIDs {
		if !roots[root] {
			return false
		}
	}
	a.ResourceIDs, b.ResourceIDs = nil, nil
	return reflect.DeepEqual(a, b)
}

// WithPreservedSourceConfiguration prevents a metadata-only save from repairing
// a legacy hold without revalidation. Actual configuration changes still fence
// old executions independently of this marker.
func WithPreservedSourceConfiguration(ctx context.Context) context.Context {
	return context.WithValue(ctx, preservedSourceConfigurationKey{}, true)
}

// NewDataSourceRepository creates a new data source repository
func NewDataSourceRepository(db *gorm.DB) interfaces.DataSourceRepository {
	return &DataSourceRepository{db: db}
}

// Create inserts a new data source record
func (r *DataSourceRepository) Create(ctx context.Context, ds *types.DataSource) error {
	if ds == nil {
		return errors.New("data source is nil")
	}
	// GORM treats false as the zero value of bool. For a field tagged
	// default:true it replaces both the INSERT value and the in-memory field
	// with true, so a caller-selected false would be lost. Capture it, force
	// the column write, then restore the struct so Create's return value (and
	// the HTTP 201 body) match the database.
	syncDeletions := ds.SyncDeletions
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(ds).Error; err != nil {
			return err
		}
		return tx.Model(&types.DataSource{}).
			Where("id = ?", ds.ID).
			UpdateColumn("sync_deletions", syncDeletions).Error
	})
	ds.SyncDeletions = syncDeletions
	return err
}

// FindByID retrieves a data source by ID
func (r *DataSourceRepository) FindByID(ctx context.Context, id string) (*types.DataSource, error) {
	if id == "" {
		return nil, errors.New("id is empty")
	}
	var ds types.DataSource
	if err := r.db.WithContext(ctx).
		Where("id = ?", id).
		Where("deleted_at IS NULL").
		First(&ds).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("data source not found")
		}
		return nil, err
	}
	return &ds, nil
}

// FindByKnowledgeBase lists all data sources for a knowledge base
func (r *DataSourceRepository) FindByKnowledgeBase(
	ctx context.Context,
	kbID string,
) ([]*types.DataSource, error) {
	if kbID == "" {
		return nil, errors.New("knowledge base id is empty")
	}
	var dataSources []*types.DataSource
	if err := r.db.WithContext(ctx).
		Where("knowledge_base_id = ?", kbID).
		Where("deleted_at IS NULL").
		Order("created_at DESC").
		Find(&dataSources).Error; err != nil {
		return nil, err
	}
	return dataSources, nil
}

// Update updates an existing data source
func (r *DataSourceRepository) Update(ctx context.Context, ds *types.DataSource) error {
	if ds == nil {
		return errors.New("data source is nil")
	}
	if ds.ID == "" {
		return errors.New("data source id is empty")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		previous, readErr := lockSyncDataSource(tx, ds.ID, ds.TenantID)
		if readErr != nil {
			return readErr
		}
		oldStatus := previous.Status
		if types.LegacyReadGuardsEnabled(tx) {
			old, err := lockSyncDataSource(tx, ds.ID, ds.TenantID)
			if err != nil {
				return err
			}
			preserve, _ := ctx.Value(preservedSourceConfigurationKey{}).(bool)
			if legacySourceKind(old.Type) &&
				((old.LegacyAccessState == "hold" && !preserve) || !legacyConfigEqual(old.Config, ds.Config) || old.
					Type != ds.Type || old.KnowledgeBaseID != ds.KnowledgeBaseID) {
				if old.TenantID != ds.TenantID || old.KnowledgeBaseID != ds.KnowledgeBaseID {
					return legacyFence("source_tenant_or_kb_rebind_denied")
				}
				// Configuration changes replace the execution, not the member's
				// permission. Fence old messages under the source lock so the next
				// manual sync can immediately use the newly validated config.
				var retainedCursor types.JSON
				if preserveExpandedWikiCheckpoint(old, ds) {
					retainedCursor = append(types.JSON(nil), old.LastSyncCursor...)
				}
				now := time.Now().UTC()
				if err := tx.Model(&types.SyncLog{}).
					Where("data_source_id=? AND (status IN ? OR execution_claimed=?)",
						ds.ID, []string{"running", "pending"}, true).
					Updates(map[string]any{
						"status": types.SyncLogStatusCanceled, "execution_claimed": false,
						"execution_generation": gorm.Expr("execution_generation + 1"),
						"finished_at":          now,
						"error_message":        "Source configuration changed; start a new sync",
					}).Error; err != nil {
					return err
				}
				if err := tx.Model(&types.DataSource{}).Where("id=?", ds.ID).
					Updates(map[string]any{
						"legacy_access_state": "active", "last_sync_cursor": retainedCursor,
						"last_sync_result": nil, "last_sync_at": nil, "error_message": "",
					}).Error; err != nil {
					return err
				}
				old.LegacyAccessState = "active"
				ds.LastSyncCursor, ds.LastSyncResult, ds.LastSyncAt, ds.ErrorMessage = retainedCursor, nil, nil, ""
				if ds.Status == types.DataSourceStatusError {
					ds.Status = types.DataSourceStatusActive
				}
			}
			ds.LegacyAccessState = old.LegacyAccessState
		}
		if err := tx.Model(ds).Omit("LegacyAccessState", "DocumentDeferrals").Updates(ds).Error; err != nil {
			return err
		}
		// GORM Updates(struct) deliberately skips zero values, which would make
		// a user-selected sync_deletions=false or manual-only schedule impossible to persist.
		newStatus := ds.Status
		if newStatus == "" {
			newStatus = oldStatus
		}
		if err := auditDataSourceStatus(tx, ds, oldStatus, newStatus,
			"configuration_or_control_update", "DataSourceRepository.Update"); err != nil {
			return err
		}
		return tx.Model(&types.DataSource{}).
			Where("id = ?", ds.ID).
			UpdateColumns(map[string]interface{}{
				"sync_deletions": ds.SyncDeletions,
				"sync_schedule":  ds.SyncSchedule,
			}).Error
	})
}

// Initial setup may persist a paused draft or an enabled source before the user
// finishes selecting resources or credentials. Scheduler status alone does not
// prove that the source has run or published content.
// The source row is already locked, matching sync admission's lock order; even
// failed executions and deleted documents permanently disqualify this exception.
// This grants no sync permit: ordinary signed admission still checks the final
// source configuration, managing actor, current authority and safety controller.
func unusedLegacySourceDraft(tx *gorm.DB, source *types.DataSource) (bool, error) {
	if (source.LegacyAccessState != "unmanaged" && source.LegacyAccessState != "active") ||
		(source.Status != types.DataSourceStatusPaused && source.Status != types.DataSourceStatusActive) ||
		source.LastSyncAt != nil || len(source.LastSyncCursor) != 0 || len(source.LastSyncResult) != 0 {
		return false, nil
	}
	var used bool
	if err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM sync_logs WHERE data_source_id=?)`,
		source.ID).Scan(&used).Error; err != nil || used {
		return false, err
	}
	err := tx.Raw(`SELECT
 EXISTS(SELECT 1 FROM feishu_legacy_resources WHERE data_source_id=?) OR
 EXISTS(SELECT 1 FROM knowledges WHERE metadata->>'datasource_id'=?)`,
		source.ID, source.ID).Scan(&used).Error
	return !used, err
}

// UpdateStatus must never write a stale snapshot of worker-owned checkpoints.
func (r *DataSourceRepository) UpdateStatus(ctx context.Context, id string, status string) error {
	if id == "" {
		return errors.New("data source id is empty")
	}
	if status != types.DataSourceStatusPaused && status != types.DataSourceStatusActive {
		return errors.New("invalid data source status")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		source, err := lockDataSourceStatus(tx, id)
		if err != nil {
			return err
		}
		if err := tx.Model(&types.DataSource{}).Where("id = ? AND deleted_at IS NULL", id).
			Updates(map[string]interface{}{"status": status, "updated_at": time.Now().UTC()}).Error; err != nil {
			return err
		}
		return auditDataSourceStatus(tx, source, source.Status, status,
			"administrator_control_update", "DataSourceRepository.UpdateStatus")
	})
}

// UpdateSyncState updates only fields managed by sync execution. GORM's
// Updates(struct) skips zero values, so use a map here to persist cleared error
// messages without broadening the generic Update method.
func (r *DataSourceRepository) UpdateSyncState(ctx context.Context, ds *types.DataSource) error {
	if ds == nil {
		return errors.New("data source is nil")
	}
	if ds.ID == "" {
		return errors.New("data source id is empty")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		source, err := lockDataSourceStatus(tx, ds.ID)
		if err != nil {
			return err
		}
		if err := tx.Model(&types.DataSource{}).
			Where("id = ? AND deleted_at IS NULL", ds.ID).
			Updates(map[string]interface{}{
				"status": gorm.Expr("CASE WHEN status = ? OR ? = ? THEN status ELSE ? END",
					types.DataSourceStatusPaused, ds.Status, types.DataSourceStatusPaused, ds.Status),
				"last_sync_at":     ds.LastSyncAt,
				"last_sync_cursor": ds.LastSyncCursor,
				"last_sync_result": ds.LastSyncResult,
				"error_message":    ds.ErrorMessage,
				"updated_at":       time.Now().UTC(),
			}).Error; err != nil {
			return err
		}
		var persisted struct{ Status string }
		if err := tx.Model(&types.DataSource{}).
			Select("status").Where("id=?", ds.ID).Take(&persisted).Error; err != nil {
			return err
		}
		return auditDataSourceStatus(tx, source, source.Status, persisted.Status,
			"sync_result_update", "DataSourceRepository.UpdateSyncState")
	})
}

// Delete performs a soft delete
func (r *DataSourceRepository) Delete(ctx context.Context, id string) error {
	if id == "" {
		return errors.New("id is empty")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if types.LegacyReadGuardsEnabled(tx) {
			// Use the same datasource-first lock order as sync admission and
			// publication. SQLite needs its writer lock before the first read.
			query := tx.Model(&types.DataSource{}).Where("id=?", id)
			if tx.Name() == "sqlite" {
				if err := query.UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
					return err
				}
			}
			var source types.DataSource
			if err := query.Clauses(clause.Locking{Strength: "UPDATE"}).First(&source).Error; err != nil {
				return err
			}
			if legacySourceKind(source.Type) {
				state, err := deletedLegacySourceState(tx, &source)
				if err != nil {
					return err
				}
				if err := tx.Model(&types.DataSource{}).Where("id=?", id).
					Update("legacy_access_state", state).Error; err != nil {
					return err
				}
			}
		}
		return tx.Where("id=?", id).Delete(&types.DataSource{}).Error
	})
}

// FindActive retrieves all active data sources (used for scheduling)
func (r *DataSourceRepository) FindActive(ctx context.Context) ([]*types.DataSource, error) {
	var dataSources []*types.DataSource
	if err := r.scheduledSources(ctx).
		Order("created_at DESC").
		Find(&dataSources).Error; err != nil {
		return nil, err
	}
	return dataSources, nil
}

func (r *DataSourceRepository) scheduledSources(ctx context.Context) *gorm.DB {
	return r.db.WithContext(ctx).Model(&types.DataSource{}).
		Where("status IN ?", []string{types.DataSourceStatusActive, types.DataSourceStatusError}).
		Where("legacy_access_state IS NULL OR legacy_access_state NOT IN ?", []string{"hold", "revoked"}).
		Where("deleted_at IS NULL").
		Where("sync_schedule != ''").
		Where(`EXISTS(SELECT 1 FROM knowledge_bases k JOIN tenants t ON t.id=k.tenant_id
WHERE k.id=data_sources.knowledge_base_id AND k.tenant_id=data_sources.tenant_id
AND k.deleted_at IS NULL AND t.status='active' AND t.deleted_at IS NULL)`)
}

// ScheduledSyncCandidates never loads encrypted connector configuration. The
// ordinary admission path reloads and checks the current source before enqueue.
func (r *DataSourceRepository) ScheduledSyncCandidates(
	ctx context.Context, after string, limit int,
) ([]*types.DataSource, error) {
	if limit < 1 || limit > 64 {
		limit = 32
	}
	var rows []*types.DataSource
	err := r.scheduledSources(ctx).Select(
		"id,tenant_id,knowledge_base_id,type,status,sync_schedule,legacy_access_state,created_at",
	).Where("id>?", after).Order("id").Limit(limit).Find(&rows).Error
	return rows, err
}

// SyncLogRepository provides data access for sync logs
type SyncLogRepository struct {
	db *gorm.DB
}

// NewSyncLogRepository creates a new sync log repository
func NewSyncLogRepository(db *gorm.DB) interfaces.SyncLogRepository {
	return &SyncLogRepository{db: db}
}

// Create inserts a new sync log entry
func (r *SyncLogRepository) Create(ctx context.Context, log *types.SyncLog) error {
	if log == nil {
		return errors.New("sync log is nil")
	}
	if err := r.db.WithContext(ctx).Create(log).Error; err != nil {
		return err
	}
	return nil
}

// CreateIfNoRunning serializes admission on the owning datasource row. The
// no-op UPDATE acquires a write lock on SQLite before the running-log query;
// server databases use FOR UPDATE (SQLite does not support it).
// The transaction ends before enqueue/network work; unrelated datasources
// have independent row locks on server databases. SQLite serializes short writes.
func (r *SyncLogRepository) CreateIfNoRunning(ctx context.Context, log *types.SyncLog) (bool, error) {
	if log == nil || log.DataSourceID == "" || log.Status != types.SyncLogStatusRunning {
		return false, errors.New("running sync log with datasource id is required")
	}
	created := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockSyncDataSource(tx, log.DataSourceID, log.TenantID); err != nil {
			return err
		}
		// Reuse startup's stale-heartbeat policy at admission as well: a worker
		// crash must not wedge this datasource until another process restart.
		if err := tx.Model(&types.SyncLog{}).
			Where("execution_claimed = ?", true).
			Where("data_source_id = ? AND status = ? AND "+staleSyncHeartbeatSQL(tx),
				log.DataSourceID, types.SyncLogStatusRunning, time.Now().UTC().Add(-types.SyncExecutionStaleAfter)).
			Updates(map[string]interface{}{
				"status": types.SyncLogStatusFailed, "execution_claimed": false,
				"execution_generation": gorm.Expr("execution_generation + 1"), "finished_at": time.Now().UTC(),
				"error_message": "Sync interrupted after stale execution",
			}).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&types.SyncLog{}).
			Where("data_source_id = ? AND status IN ?", log.DataSourceID,
				[]string{types.SyncLogStatusRunning, "pending"}).
			Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return nil
		}
		if err := tx.Create(log).Error; err != nil {
			return err
		}
		created = true
		return nil
	})
	return created && err == nil, err
}

// FindByID retrieves a sync log by ID.
func (r *SyncLogRepository) FindByID(ctx context.Context, id string) (*types.SyncLog, error) {
	if id == "" {
		return nil, errors.New("id is empty")
	}
	var log types.SyncLog
	if err := r.db.WithContext(ctx).
		Where("id = ?", id).
		First(&log).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("sync log not found")
		}
		return nil, err
	}
	return &log, nil
}

// FindByDataSource lists sync logs for a data source with pagination
func (r *SyncLogRepository) FindByDataSource(
	ctx context.Context,
	dsID string,
	limit int,
	offset int,
) ([]*types.SyncLog, error) {
	if dsID == "" {
		return nil, errors.New("data source id is empty")
	}
	if limit <= 0 {
		limit = 10
	}
	if offset < 0 {
		offset = 0
	}
	var logs []*types.SyncLog
	if err := r.db.WithContext(ctx).
		Where("data_source_id = ?", dsID).
		Order("started_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&logs).Error; err != nil {
		return nil, err
	}
	return logs, nil
}

// FindLatest retrieves the most recent sync log for a data source
func (r *SyncLogRepository) FindLatest(ctx context.Context, dsID string) (*types.SyncLog, error) {
	if dsID == "" {
		return nil, errors.New("data source id is empty")
	}
	var log types.SyncLog
	if err := r.db.WithContext(ctx).
		Where("data_source_id = ?", dsID).
		Order("started_at DESC").
		Limit(1).
		First(&log).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &log, nil
}

// HasRunningSync checks if a data source has any sync currently in "running" status.
func (r *SyncLogRepository) HasRunningSync(ctx context.Context, dsID string) (bool, error) {
	if dsID == "" {
		return false, errors.New("data source id is empty")
	}
	var count int64
	if err := r.db.WithContext(ctx).
		Model(&types.SyncLog{}).
		Where("data_source_id = ?", dsID).
		Where("status = ?", types.SyncLogStatusRunning).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// Update updates an existing sync log entry
func (r *SyncLogRepository) Update(ctx context.Context, log *types.SyncLog) error {
	if log == nil {
		return errors.New("sync log is nil")
	}
	if log.ID == "" {
		return errors.New("sync log id is empty")
	}
	if err := r.db.WithContext(ctx).
		Model(log).
		Where("execution_claimed = ? AND execution_generation = ?", false, log.ExecutionGeneration).
		Omit("ExecutionClaimed", "ExecutionGeneration").
		Updates(log).Error; err != nil {
		return err
	}
	return nil
}

// UpdateResult updates only fields produced by sync execution. Use an explicit
// map so empty error messages are written when a later sync succeeds.
func (r *SyncLogRepository) UpdateResult(ctx context.Context, log *types.SyncLog) error {
	if log == nil {
		return errors.New("sync log is nil")
	}
	if log.ID == "" {
		return errors.New("sync log id is empty")
	}
	if err := r.db.WithContext(ctx).
		Model(&types.SyncLog{}).
		Where("id = ?", log.ID).
		Where("execution_claimed = ? AND execution_generation = ?", false, log.ExecutionGeneration).
		Updates(map[string]interface{}{
			"status":        log.Status,
			"finished_at":   log.FinishedAt,
			"items_total":   log.ItemsTotal,
			"items_created": log.ItemsCreated,
			"items_updated": log.ItemsUpdated,
			"items_deleted": log.ItemsDeleted,
			"items_skipped": log.ItemsSkipped,
			"items_failed":  log.ItemsFailed,
			"error_message": log.ErrorMessage,
			"result":        log.Result,
			"updated_at":    time.Now().UTC(),
		}).Error; err != nil {
		return err
	}
	return nil
}

// CancelPendingByDataSource marks all non-terminal sync logs for a data source as canceled.
func (r *SyncLogRepository) CancelPendingByDataSource(ctx context.Context, dsID string) error {
	if dsID == "" {
		return errors.New("data source id is empty")
	}
	now := time.Now().UTC()
	return r.db.WithContext(ctx).
		Model(&types.SyncLog{}).
		Where("data_source_id = ?", dsID).
		Where("status IN ?", []string{types.SyncLogStatusRunning, "pending"}).
		Updates(map[string]interface{}{
			"status":               types.SyncLogStatusCanceled,
			"execution_claimed":    false,
			"execution_generation": gorm.Expr("execution_generation + 1"),
			"finished_at":          &now,
			"error_message":        "data source deleted",
		}).Error
}

// CleanupOldLogs deletes sync logs older than the retention period
func (r *SyncLogRepository) CleanupOldLogs(ctx context.Context, retentionDays int) error {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	// Delete logs older than the retention period
	if err := r.db.WithContext(ctx).
		Where("started_at < NOW() - INTERVAL ? DAY", retentionDays).
		Delete(&types.SyncLog{}).Error; err != nil {
		return err
	}
	return nil
}
