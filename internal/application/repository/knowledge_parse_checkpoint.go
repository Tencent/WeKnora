package repository

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// A parse checkpoint is private prepared input, not a retrievable chunk or
// a dispatchable task. Reuse the existing durable pending-operation store
// so retries on another worker do not require shared local files.
const preparedParseTask = "knowledge:prepared_parse"

const (
	// PreparedParseMaxBytes bounds checkpoint writes and reads per document.
	PreparedParseMaxBytes = 4 << 20
	preparedParseLifetime = 48 * time.Hour
)

// PreparedParseStore is optional for non-SQL repositories.
type PreparedParseStore interface {
	LoadPreparedParse(context.Context, *types.Knowledge, int, string) (json.RawMessage, error)
	SavePreparedParse(context.Context, *types.Knowledge, int, string, json.RawMessage) error
}

func preparedParseRows(tx *gorm.DB, k *types.Knowledge) *gorm.DB {
	return tx.Model(&types.TaskPendingOp{}).Where(
		"tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ?",
		k.TenantID, preparedParseTask, types.TaskScopeKnowledge, k.ID)
}

func preparedParseKey(attempt int, key string) string {
	return strconv.Itoa(attempt) + ":" + key
}

// withParseOwner checks the active attempt, source ownership and absence
// of a published handoff under the same locks as publication. Check the
// source hash too: path equality alone is not sufficient for reuse.
func eligiblePreparedParse(k, current *types.Knowledge) bool {
	return current.Type == "file" && k.Type == "file" &&
		current.ParseStatus == types.ParseStatusProcessing &&
		current.ProcessedAt == nil && current.StorageSize == 0 &&
		k.FileHash != "" && k.FileHash == current.FileHash &&
		k.FileType == current.FileType && k.FileName == current.FileName &&
		k.Title == current.Title
}

func (r *knowledgeRepository) LoadPreparedParse(
	ctx context.Context, k *types.Knowledge, attempt int, key string,
) (json.RawMessage, error) {
	var result json.RawMessage
	err := r.withParseOwner(ctx, k, attempt, func(tx *gorm.DB, current *types.Knowledge) error {
		if !eligiblePreparedParse(k, current) {
			return nil
		}
		var row types.TaskPendingOp
		if err := preparedParseRows(tx, k).
			Where("dedup_key = ? AND enqueued_at >= ?", preparedParseKey(attempt, key),
				time.Now().UTC().Add(-preparedParseLifetime)).
			Order("id DESC").Limit(1).Find(&row).Error; err != nil {
			return err
		}
		if len(row.Payload) <= PreparedParseMaxBytes {
			result = row.Payload
		}
		return nil
	})
	return result, err
}

func (r *knowledgeRepository) SavePreparedParse(
	ctx context.Context, k *types.Knowledge, attempt int, key string, payload json.RawMessage,
) error {
	if len(payload) == 0 || len(payload) > PreparedParseMaxBytes || !json.Valid(payload) {
		return nil
	}
	return r.withParseOwner(ctx, k, attempt, func(tx *gorm.DB, current *types.Knowledge) error {
		if !eligiblePreparedParse(k, current) {
			return nil
		}
		// First writer wins. A different effective configuration must miss
		// the checkpoint rather than let a slow delivery replace it.
		var count int64
		if err := preparedParseRows(tx, k).Count(&count).Error; err != nil || count != 0 {
			return err
		}
		return tx.Create(&types.TaskPendingOp{
			TenantID: k.TenantID, TaskType: preparedParseTask,
			Scope: types.TaskScopeKnowledge, ScopeID: k.ID,
			Op: "prepared", DedupKey: preparedParseKey(attempt, key),
			Payload: payload, EnqueuedAt: time.Now().UTC(),
		}).Error
	})
}

func deletePreparedParse(tx *gorm.DB, k *types.Knowledge) error {
	if k.Type != "file" || k.FileHash == "" {
		return nil
	}
	return preparedParseRows(tx, k).Delete(&types.TaskPendingOp{}).Error
}

// ReapPreparedParses bounds retention for interrupted workers and abandoned,
// deleted or failed documents, including those with no remaining deliveries.
func ReapPreparedParses(ctx context.Context, db *gorm.DB, now time.Time) error {
	return db.WithContext(ctx).Where("task_type = ? AND scope = ?", preparedParseTask, types.TaskScopeKnowledge).
		Where(`(enqueued_at < ? OR NOT EXISTS (SELECT 1 FROM knowledges k
			WHERE k.id = task_pending_ops.scope_id AND k.tenant_id = task_pending_ops.tenant_id
			AND k.deleted_at IS NULL AND k.parse_status IN ? AND k.processed_at IS NULL))`,
			now.UTC().Add(-preparedParseLifetime), []string{types.ParseStatusPending, types.ParseStatusProcessing}).
		Delete(&types.TaskPendingOp{}).Error
}
