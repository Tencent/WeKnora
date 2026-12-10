package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrKnowledgeNotFound = errors.New("knowledge not found")

// likeEscapeChar is the SQL ESCAPE character paired with escapeLikeKeyword.
const likeEscapeChar = `\`

// escapeLikeKeyword escapes SQL LIKE wildcards (%, _) in a keyword
// so they are treated as literal characters.
func escapeLikeKeyword(keyword string) string {
	keyword = strings.ReplaceAll(keyword, `\`, `\\`)
	keyword = strings.ReplaceAll(keyword, "%", `\%`)
	keyword = strings.ReplaceAll(keyword, "_", `\_`)
	return keyword
}

// omitFieldsOnUpdate defines fields to omit when updating knowledge.
//
// PendingSubtasksCount is deliberately omitted from every full-row Save:
// it is an orchestration counter owned exclusively by the atomic helpers
// SetFinalizing (seed), FinalizeSubtask (decrement+promote) and the
// explicit UpdateKnowledgeColumns resets (cancel/reparse). A generic
// UpdateKnowledge call persists the WHOLE in-memory struct, so any
// concurrent enrichment subtask that loaded the row, did slow work
// (e.g. an LLM call), then saved an unrelated field would otherwise
// write back the STALE counter it read at load time — clobbering the
// decrements other subtasks performed in the meantime. That made the
// counter jump back up and never reach zero (the "stuck
// pending_subtasks_count / never promoted to completed" bug). Omitting
// the column here means Save can never touch it.
var omitFieldsOnUpdate = []string{"DeletedAt", "PendingSubtasksCount"}

// knowledgeRepository implements knowledge base and knowledge repository interface
type knowledgeRepository struct {
	db *gorm.DB
}

// NewKnowledgeRepository creates a new knowledge repository
func NewKnowledgeRepository(db *gorm.DB) interfaces.KnowledgeRepository {
	return &knowledgeRepository{db: db}
}

// CreateKnowledge creates knowledge
func (r *knowledgeRepository) CreateKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	knowledge.ErrorMessage = common.CleanInvalidUTF8(knowledge.ErrorMessage)
	err := r.db.WithContext(ctx).Create(knowledge).Error
	return err
}

// GetKnowledgeByID gets knowledge
func (r *knowledgeRepository) GetKnowledgeByID(
	ctx context.Context,
	tenantID uint64,
	id string,
) (*types.Knowledge, error) {
	var knowledge types.Knowledge
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).First(&knowledge).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKnowledgeNotFound
		}
		return nil, err
	}
	return &knowledge, nil
}

// GetKnowledgeByIDOnly returns knowledge by ID without tenant filter (for permission resolution).
func (r *knowledgeRepository) GetKnowledgeByIDOnly(ctx context.Context, id string) (*types.Knowledge, error) {
	var knowledge types.Knowledge
	if err := r.db.WithContext(ctx).Where("id = ?", id).First(&knowledge).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrKnowledgeNotFound
		}
		return nil, err
	}
	return &knowledge, nil
}

// ListKnowledgeByKnowledgeBaseID lists all knowledge in a knowledge base
func (r *knowledgeRepository) ListKnowledgeByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) ([]*types.Knowledge, error) {
	var knowledges []*types.Knowledge
	if err := r.db.WithContext(ctx).Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Order("created_at DESC").Find(&knowledges).Error; err != nil {
		return nil, err
	}
	return knowledges, nil
}

// ListKnowledgeProfileRows selects only the columns the knowledge-base
// description aggregation needs. Documents still in "finalizing" are
// included on purpose: their title and file type already count, and the
// summary task that completes them re-triggers the aggregation with their
// profile attached.
func (r *knowledgeRepository) ListKnowledgeProfileRows(
	ctx context.Context, tenantID uint64, kbID string,
) ([]*types.KnowledgeProfileRow, error) {
	var rows []*types.KnowledgeProfileRow
	err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Select("id", "title", "file_name", "file_type", "folder_path", "created_at", "profile").
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Where("parse_status IN ?", []string{types.ParseStatusCompleted, types.ParseStatusFinalizing}).
		Where("enable_status = ?", "enabled").
		Order("created_at ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// applyKnowledgeListFilter applies the optional filter dimensions of
// KnowledgeListFilter to a GORM query. Tenant / knowledge base scoping must be
// applied by the caller before invoking this helper.
func applyKnowledgeListFilter(query *gorm.DB, filter types.KnowledgeListFilter) *gorm.DB {
	if len(filter.TagIDs) > 0 {
		query = query.Where(
			"knowledges.id IN (SELECT knowledge_id FROM knowledge_tag_relations WHERE tag_id IN (?))",
			filter.TagIDs,
		)
	}
	if filter.Keyword != "" {
		// Case-insensitive (LOWER … LIKE LOWER) so keyword search matches
		// regardless of the stored casing — consistent with the sibling
		// LOWER() filters in this file and with the client-side `search kb`
		// / `search sessions` filters. Plain LIKE is case-sensitive in
		// Postgres, which surprised callers searching with lowercase.
		escaped := strings.ToLower(escapeLikeKeyword(filter.Keyword))
		query = query.Where(
			"(LOWER(file_name) LIKE ? ESCAPE ? OR LOWER(title) LIKE ? ESCAPE ?)",
			"%"+escaped+"%", likeEscapeChar, "%"+escaped+"%", likeEscapeChar,
		)
	}
	// FileType and Source share the same special-case routing onto `type` for
	// the "manual" / "url" values, so callers can pick either control.
	applyTypeOrFileType := func(q *gorm.DB, val string) *gorm.DB {
		switch val {
		case "":
			return q
		case "manual", "url":
			return q.Where("type = ?", val)
		default:
			return q.Where("file_type = ?", val)
		}
	}
	query = applyTypeOrFileType(query, filter.FileType)
	if filter.Source != "" {
		switch filter.Source {
		case "manual", "url":
			query = query.Where("type = ?", filter.Source)
		default:
			query = query.Where("channel = ?", filter.Source)
		}
	}
	if filter.ParseStatus != "" {
		query = query.Where("parse_status = ?", filter.ParseStatus)
	} else {
		// Hide rows that are mid-deletion so an async delete never lingers in the
		// document list as if it were a normal entry (issue #2192). The delete
		// pipeline marks the row `deleting` before tearing down its resources; a
		// row whose delete task exhausts its retries is flipped to `failed` by the
		// dead-letter callback and stays visible so the failure remains actionable.
		query = query.Where("parse_status <> ?", types.ParseStatusDeleting)
	}
	if !filter.UpdatedFrom.IsZero() {
		query = query.Where("updated_at >= ?", filter.UpdatedFrom)
	}
	if !filter.UpdatedTo.IsZero() {
		query = query.Where("updated_at <= ?", filter.UpdatedTo)
	}
	switch filter.FolderScope {
	case types.FolderScopeExact:
		query = query.Where("folder_path = ?", filter.FolderPath)
	case types.FolderScopeSubtree:
		// An empty path means "the whole knowledge base", so no predicate is
		// needed; otherwise match the folder itself plus everything below it.
		if filter.FolderPath != "" {
			query = query.Where(
				"(folder_path = ? OR folder_path LIKE ? ESCAPE ?)",
				filter.FolderPath,
				escapeLikeKeyword(filter.FolderPath)+"/%",
				likeEscapeChar,
			)
		}
	}
	return query
}

// knowledgeListOrderClause 只从固定白名单生成排序语句，避免将请求参数直接拼入 SQL。
func knowledgeListOrderClause(filter types.KnowledgeListFilter) string {
	// 零值保留仓储层和公开接口原有的创建时间倒序行为。
	column := "created_at"
	switch filter.SortBy {
	case types.KnowledgeListSortByUpdatedAt:
		column = "updated_at"
	case types.KnowledgeListSortByFileName:
		// 与前端展示名称保持一致：文件名为空时依次使用标题和来源。
		column = "LOWER(COALESCE(NULLIF(file_name, ''), NULLIF(title, ''), source))"
	}

	direction := "DESC"
	if filter.SortOrder == types.KnowledgeListSortAscending {
		direction = "ASC"
	}
	return fmt.Sprintf("%s %s", column, direction)
}

// ListPagedKnowledgeByKnowledgeBaseID lists all knowledge in a knowledge base with pagination
func (r *knowledgeRepository) ListPagedKnowledgeByKnowledgeBaseID(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	page *types.Pagination,
	filter types.KnowledgeListFilter,
) ([]*types.Knowledge, int64, error) {
	var knowledges []*types.Knowledge
	var total int64

	scope := func(q *gorm.DB) *gorm.DB {
		return applyKnowledgeListFilter(
			q.Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID),
			filter,
		)
	}

	if err := scope(r.db.WithContext(ctx).Model(&types.Knowledge{})).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	if err := scope(r.db.WithContext(ctx)).
		Order(knowledgeListOrderClause(filter)).
		// 相同排序值使用主键兜底，保证 OFFSET 分页顺序稳定。
		Order("id ASC").
		Offset(page.Offset()).
		Limit(page.Limit()).
		Find(&knowledges).Error; err != nil {
		return nil, 0, err
	}

	return knowledges, total, nil
}

// ListKnowledgeFolderCounts aggregates how many knowledge entries live directly
// in each folder of a knowledge base. Rows mid-deletion are excluded so the
// sidebar tree counts match the document list.
func (r *knowledgeRepository) ListKnowledgeFolderCounts(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) ([]*types.KnowledgeFolderCount, error) {
	var counts []*types.KnowledgeFolderCount
	if err := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Select("folder_path AS folder_path, COUNT(*) AS count").
		Where("tenant_id = ? AND knowledge_base_id = ? AND parse_status <> ?",
			tenantID, kbID, types.ParseStatusDeleting).
		Group("folder_path").
		Find(&counts).Error; err != nil {
		return nil, err
	}
	return counts, nil
}

// UpdateKnowledgeFolderPath files the given knowledge entries under folderPath.
// Only the display/navigation column is touched: chunks, embeddings and the
// stored file are unaffected, which is why re-filing needs no re-processing.
// Returns the number of affected rows.
func (r *knowledgeRepository) UpdateKnowledgeFolderPath(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	ids []string,
	folderPath string,
) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	result := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND id IN (?)", tenantID, kbID, ids).
		Updates(map[string]interface{}{"folder_path": folderPath, "updated_at": time.Now()})
	if result.Error != nil {
		return 0, result.Error
	}
	return result.RowsAffected, nil
}

// RenameKnowledgeFolderPath rewrites folder_path for a folder and every folder
// below it, which is how a folder rename or move is applied. Renaming onto an
// existing path merges the two folders. Returns the number of affected rows.
func (r *knowledgeRepository) RenameKnowledgeFolderPath(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	from string,
	to string,
) (int64, error) {
	if from == "" {
		return 0, errors.New("source folder path is required")
	}

	// The rewrite is done row by row rather than with SQL string functions so it
	// behaves identically on PostgreSQL and SQLite.
	var rows []*types.Knowledge
	if err := r.db.WithContext(ctx).
		Select("id", "folder_path").
		Where("tenant_id = ? AND knowledge_base_id = ? AND (folder_path = ? OR folder_path LIKE ? ESCAPE ?)",
			tenantID, kbID, from, escapeLikeKeyword(from)+"/%", likeEscapeChar).
		Find(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}

	// Group by destination so each distinct rewrite is a single UPDATE.
	byTarget := map[string][]string{}
	for _, row := range rows {
		suffix := strings.TrimPrefix(row.FolderPath, from)
		byTarget[types.NormalizeKnowledgeFolderPath(to+suffix)] = append(
			byTarget[types.NormalizeKnowledgeFolderPath(to+suffix)], row.ID)
	}

	var affected int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for target, targetIDs := range byTarget {
			result := tx.Model(&types.Knowledge{}).
				Where("tenant_id = ? AND knowledge_base_id = ? AND id IN (?)", tenantID, kbID, targetIDs).
				Updates(map[string]interface{}{"folder_path": target, "updated_at": time.Now()})
			if result.Error != nil {
				return result.Error
			}
			affected += result.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return affected, nil
}

// UpdateKnowledge updates knowledge information.
//
// A row a delete already claimed is left untouched and reported as success, so
// the worker call sites that treat a write error as "retry this attempt" do not
// start spinning on a row that is going away. Callers that must tell the
// difference - an index rebuild answering a user - use
// UpdateKnowledgeUnlessDeleting instead.
func (r *knowledgeRepository) UpdateKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	_, err := r.updateUnlessDeleting(ctx, knowledge)
	return err
}

// UpdateKnowledgeUnlessDeleting persists the row and reports whether the write
// landed. false means the row is gone or a delete owns it; either way the caller
// must not proceed as if its change had been applied.
func (r *knowledgeRepository) UpdateKnowledgeUnlessDeleting(
	ctx context.Context,
	knowledge *types.Knowledge,
) (bool, error) {
	return r.updateUnlessDeleting(ctx, knowledge)
}

func (r *knowledgeRepository) updateUnlessDeleting(
	ctx context.Context,
	knowledge *types.Knowledge,
) (bool, error) {
	knowledge.ErrorMessage = common.CleanInvalidUTF8(knowledge.ErrorMessage)
	omit := omitFieldsOnUpdate
	// Legacy/unit-test schemas created before custom_metadata should continue
	// to support unrelated updates when the caller did not provide the field.
	if knowledge.CustomMetadata == nil {
		omit = append(append([]string{}, omitFieldsOnUpdate...), "custom_metadata")
	}
	// The "not being deleted" guard has to live in the WHERE clause, not in a
	// read-then-write check: the worker paths read the row's status and write it
	// one round trip later, so a claim landing between the two would be undone by
	// the stale snapshot. The document would leave the deleting state, lose its
	// delete reason, reappear in the list, and resume fanning out enrichment
	// subtasks.
	//
	// Select("*") keeps Save's semantics of writing zero values, which a plain
	// Updates on the struct would silently drop. It is not a full equivalent:
	// because Model and Dest differ, gorm assigns into a throwaway struct, so the
	// caller's knowledge keeps its old UpdatedAt even though the column advances.
	res := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("id = ?", knowledge.ID).
		Where("parse_status <> ?", types.ParseStatusDeleting).
		Select("*").
		Omit(omit...).
		Updates(knowledge)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		// Two causes: the row is gone, or a delete owns it. Debug rather than Warn
		// because racing a delete is expected here and no caller can act on it.
		logger.Debugf(ctx, "update knowledge %s skipped: row is missing or claimed for deletion",
			knowledge.ID)
		return false, nil
	}
	return true, nil
}

// UpdateKnowledgeBatch saves every field of each row and has no
// caller today. It goes through the same per-row guard as UpdateKnowledge rather
// than one Save over the slice, so wiring it up later cannot pull a row a delete
// already owns back out of the deleting state.
func (r *knowledgeRepository) UpdateKnowledgeBatch(ctx context.Context, knowledgeList []*types.Knowledge) error {
	if len(knowledgeList) == 0 {
		return nil
	}
	// One statement per row, so a claimed row is skipped without dragging the
	// rows around it into the same write. There is no caller to weigh against the
	// extra round trips.
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scoped := &knowledgeRepository{db: tx}
		for _, knowledge := range knowledgeList {
			if knowledge == nil {
				continue
			}
			if err := scoped.UpdateKnowledge(ctx, knowledge); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeleteKnowledge deletes knowledge
func (r *knowledgeRepository) DeleteKnowledge(ctx context.Context, tenantID uint64, id string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, id).Delete(&types.Knowledge{}).Error
}

// DeleteKnowledge deletes knowledge
func (r *knowledgeRepository) DeleteKnowledgeList(ctx context.Context, tenantID uint64, ids []string) error {
	return r.db.WithContext(ctx).Where("tenant_id = ? AND id in ?", tenantID, ids).Delete(&types.Knowledge{}).Error
}

// DeleteKnowledgeListReporting soft-deletes every row that is still live and
// reports which IDs this call removed. The terminal soft delete is the only
// place where two concurrent deletes of the same document can be ordered, so
// callers use this result to decide whether they own the side effects (storage
// accounting, audit records) that follow.
//
// The soft-delete scope already excludes rows another delete removed, so the
// common case writes every requested row in one statement and needs no second
// query. Only when the affected count says another delete won some of them does
// the stamp decide which rows this call really removed.
func (r *knowledgeRepository) DeleteKnowledgeListReporting(
	ctx context.Context, tenantID uint64, ids []string,
) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var live []string
	if err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND id in ?", tenantID, ids).
		Pluck("id", &live).Error; err != nil {
		return nil, err
	}
	if len(live) == 0 {
		return nil, nil
	}
	// deleted_at doubles as the ownership mark: one statement stamps the same
	// timestamp on every row it removes, so a row a concurrent delete removed
	// between the read above and this write never carries the stamp and cannot be
	// mistaken for ours.
	stamp := time.Now()
	removed, err := softDeleteKnowledgeRows(ctx, r.db, tenantID, live, stamp)
	if err != nil {
		return nil, err
	}
	if int(removed) == len(live) {
		return live, nil
	}
	var owned []string
	if err := r.db.WithContext(ctx).Unscoped().Model(&types.Knowledge{}).
		Where("tenant_id = ? AND id in ? AND deleted_at = ?", tenantID, live, stamp).
		Pluck("id", &owned).Error; err != nil {
		return nil, err
	}
	return owned, nil
}

// DeleteKnowledgeListReportingAndChargeStorage is DeleteKnowledgeListReporting
// with the tenant's storage deduction folded into the same transaction.
//
// The two writes must commit together. Split apart, the rows are already gone by
// the time the deduction runs, so a failed deduction can only be logged and the
// tenant keeps counting capacity it no longer holds — forever, because nothing
// re-derives storage_used from the rows. Committing them as a pair makes the
// outcome binary: either the rows disappear and the tenant is charged, or
// nothing changes and the caller can retry.
//
// Writing tenants from here is deliberate. Atomicity is the requirement, and a
// one-table repository boundary cannot express it; sharing a transaction across
// two repositories would push gorm handles into the service layer, which is the
// worse trade.
//
// The delta is computed from the rows themselves rather than from a caller's
// in-memory copy, so a row whose size changed after the caller's snapshot is
// still charged what it actually occupied.
func (r *knowledgeRepository) DeleteKnowledgeListReportingAndChargeStorage(
	ctx context.Context, tenantID uint64, ids []string,
) ([]string, int64, error) {
	if len(ids) == 0 {
		return nil, 0, nil
	}
	var owned []string
	var charged int64
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var live []string
		if err := tx.Model(&types.Knowledge{}).
			Where("tenant_id = ? AND id in ?", tenantID, ids).
			Pluck("id", &live).Error; err != nil {
			return err
		}
		if len(live) == 0 {
			return nil
		}
		// deleted_at doubles as the ownership mark: one statement stamps the same
		// timestamp on every row it removes, so a row a concurrent delete removed
		// in between never carries the stamp and cannot be mistaken for ours.
		stamp := time.Now()
		removed, err := softDeleteKnowledgeRows(ctx, tx, tenantID, live, stamp)
		if err != nil {
			return err
		}
		owned = live
		if int(removed) != len(live) {
			owned = nil
			if err := tx.Unscoped().Model(&types.Knowledge{}).
				Where("tenant_id = ? AND id in ? AND deleted_at = ?", tenantID, live, stamp).
				Pluck("id", &owned).Error; err != nil {
				return err
			}
		}
		if len(owned) == 0 {
			return nil
		}
		// Unscoped: the rows were just soft-deleted and the default scope would
		// hide them.
		var sizes []int64
		if err := tx.Unscoped().Model(&types.Knowledge{}).
			Where("id in ?", owned).
			Pluck("storage_size", &sizes).Error; err != nil {
			return err
		}
		for _, size := range sizes {
			charged -= size
		}
		if charged == 0 {
			return nil
		}
		return chargeTenantStorageInTx(ctx, tx, tenantID, charged)
	})
	if err != nil {
		return nil, 0, err
	}
	return owned, charged, nil
}

// softDeletedErrorMessage is the terminal message a row claimed for deletion
// reports once the delete succeeded. Nothing reads it — the row is invisible to
// every listing — but "deleting" plus the claim's "delete started" text would
// describe a delete still in progress, and anyone inspecting the table later
// should see what actually happened.
const softDeletedErrorMessage = "deleted by user"

// softDeleteKnowledgeRows soft-deletes the given live rows and reports how many
// it removed; the callers compare that count against what they asked for to
// learn whether a concurrent delete took some of them.
//
// deleted_at, the parse status and the error message are written in one
// statement because deleted_at is also the ownership mark: the stamp and the
// terminal status must land together, or a row can be removed while still
// claiming to be mid-delete — the zombie this settlement exists to prevent.
//
// Only a row claimed as 'deleting' is given a terminal status and a reason. A
// row that was never claimed — the ordinary delete of a completed document —
// keeps its parse status and error message: the document is gone, nothing
// supersedes those values, and rewriting a finished parse as "failed" would
// report a failure that never happened. The test is made in SQL through CASE on
// the row's own columns, which both PostgreSQL and SQLite evaluate against the
// pre-update values, so the whole batch stays one statement.
//
// db is the caller's handle: the plain delete passes r.db, the variant that
// charges storage passes its transaction so the two writes commit together.
func softDeleteKnowledgeRows(
	ctx context.Context, db *gorm.DB, tenantID uint64, ids []string, stamp time.Time,
) (int64, error) {
	res := db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND id in ?", tenantID, ids).
		Updates(map[string]interface{}{
			"deleted_at": stamp,
			"parse_status": gorm.Expr(
				"CASE WHEN parse_status = ? THEN ? ELSE parse_status END",
				types.ParseStatusDeleting, types.ParseStatusFailed,
			),
			"error_message": gorm.Expr(
				"CASE WHEN parse_status = ? THEN ? ELSE error_message END",
				types.ParseStatusDeleting, softDeletedErrorMessage,
			),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// chargeTenantStorageInTx applies delta to the tenant's storage counter inside
// the caller's transaction, clamping at zero.
//
// The row is locked because the counter is a read-modify-write: two deletes in
// the same tenant committing concurrently would otherwise lose an update. The
// clamp mirrors AdjustStorageUsed — a negative counter means some earlier
// accounting already drifted and must not be allowed to grow.
func chargeTenantStorageInTx(ctx context.Context, tx *gorm.DB, tenantID uint64, delta int64) error {
	var tenant types.Tenant
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&tenant, tenantID).Error; err != nil {
		return err
	}
	tenant.StorageUsed += delta
	if tenant.StorageUsed < 0 {
		logger.Errorf(ctx, "tenant storage used is negative %d: %d", tenant.ID, tenant.StorageUsed)
		tenant.StorageUsed = 0
	}
	return tx.Model(&types.Tenant{}).
		Where("id = ?", tenant.ID).
		Update("storage_used", tenant.StorageUsed).Error
}

// GetKnowledgeBatch gets knowledge in batch
func (r *knowledgeRepository) GetKnowledgeBatch(
	ctx context.Context, tenantID uint64, ids []string,
) ([]*types.Knowledge, error) {
	var knowledge []*types.Knowledge
	if err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Find(&knowledge).Error; err != nil {
		return nil, err
	}
	return knowledge, nil
}

// GetKnowledgeBatchByIDOnly gets knowledge in batch without a tenant filter.
func (r *knowledgeRepository) GetKnowledgeBatchByIDOnly(
	ctx context.Context, ids []string,
) ([]*types.Knowledge, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var knowledge []*types.Knowledge
	if err := r.db.WithContext(ctx).Where("id IN ?", ids).Find(&knowledge).Error; err != nil {
		return nil, err
	}
	return knowledge, nil
}

// CheckKnowledgeExists checks if knowledge already exists
func (r *knowledgeRepository) CheckKnowledgeExists(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	params *types.KnowledgeCheckParams,
) (bool, *types.Knowledge, error) {
	// Failed rows never block a retry, and neither do rows whose deletion is
	// in flight: a deleting row is on its way out, so an upload landing while
	// the async delete task is still queued/running ends with exactly one
	// live row whichever way the task concludes (success soft-deletes the old
	// row; exhaustion marks it failed). Letting deleting rows block the
	// duplicate check turned a task that never finishes into a permanent
	// "document already exists" that only manual SQL could clear (issue #3338).
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parse_status NOT IN ?",
			tenantID, kbID, []string{"failed", "deleting"})

	if params.ExcludeKnowledgeID != "" {
		query = query.Where("id <> ?", params.ExcludeKnowledgeID)
	}

	switch params.Type {
	case "file":
		if params.DataSourceID != "" && params.ExternalID != "" {
			query = query.Where("metadata->>'datasource_id' = ? AND metadata->>'external_id' = ?",
				params.DataSourceID, params.ExternalID)
		}
		// File content is only a duplicate within the same file type. This keeps
		// same-content documents with distinct formats (for example, .md and
		// .txt) available as separate knowledge items.
		if params.FileHash != "" {
			var knowledge types.Knowledge
			duplicateQuery := query.Where("type = ? AND file_hash = ?", "file", params.FileHash)
			if params.FileType != "" {
				duplicateQuery = duplicateQuery.Where("LOWER(file_type) = ?", strings.ToLower(params.FileType))
			}
			err := duplicateQuery.First(&knowledge).Error
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return false, nil, nil
				}
				return false, nil, err
			}
			return true, &knowledge, nil
		}

		// If no hash or hash doesn't match, use filename, size, and file type.
		if params.FileName != "" && params.FileSize > 0 {
			var knowledge types.Knowledge
			duplicateQuery := query.Where(
				"type = ? AND file_name = ? AND file_size = ?",
				"file", params.FileName, params.FileSize,
			)
			if params.FileType != "" {
				duplicateQuery = duplicateQuery.Where("LOWER(file_type) = ?", strings.ToLower(params.FileType))
			}
			err := duplicateQuery.First(&knowledge).Error
			if err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return false, nil, nil
				}
				return false, nil, err
			}
			return true, &knowledge, nil
		}
	case "url":
		// If file hash exists, prioritize exact match using hash
		if params.FileHash != "" {
			var knowledge types.Knowledge
			err := query.Where("type = 'url' AND file_hash = ?", params.FileHash).First(&knowledge).Error
			if err == nil && knowledge.ID != "" {
				return true, &knowledge, nil
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil, err
			}
		}

		if params.URL != "" {
			var knowledge types.Knowledge
			err := query.Where("type = 'url' AND source = ?", params.URL).First(&knowledge).Error
			if err == nil && knowledge.ID != "" {
				return true, &knowledge, nil
			}
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return false, nil, err
			}
		}
		return false, nil, nil
	}

	// No valid parameters, default to not existing
	return false, nil, nil
}

// AminusB returns the IDs of knowledge in A that have no counterpart in B,
// comparing by file_hash as a MULTISET rather than a plain set.
//
// A plain "file_hash NOT IN (SELECT file_hash FROM B)" only asks whether a
// hash exists in B at all, so once a KB accumulates several rows sharing the
// same file_hash (e.g. the same file ingested multiple times), the diff can
// never reconcile the *count* difference: two KBs with identical distinct-hash
// sets but different row counts produce an empty diff in both directions, and
// a clone target can never converge to the source. This also breaks on MySQL
// when B contains a NULL file_hash, because NOT IN then yields no rows at all.
//
// The multiset diff is computed in Go rather than SQL: we only pull
// (id, file_hash) for A plus per-hash counts for B, then keep A's surplus
// copies. This avoids window functions (unsupported on MySQL 5.7 / MariaDB)
// and the O(n^2) correlated-subquery ranking that would otherwise be needed
// there. Clone is a background job over at most a few thousand rows, so the
// two lightweight two-column reads are cheap.
//
// Rows with a NULL/empty file_hash carry no reliable identity (unparsed /
// passage knowledge), so they are always treated as present-only-in-A to
// avoid collapsing distinct rows into one.
func (r *knowledgeRepository) AminusB(
	ctx context.Context,
	Atenant uint64, A string,
	Btenant uint64, B string,
) ([]string, error) {
	type hashRow struct {
		ID       string
		FileHash string
	}
	// Order so the retained (matched) copies are the earliest ones and the
	// surplus we return is deterministic across runs.
	var aRows []hashRow
	if err := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Select("id, file_hash").
		Where("tenant_id = ? AND knowledge_base_id = ?", Atenant, A).
		Order("file_hash, created_at, id").
		Find(&aRows).Error; err != nil {
		return nil, err
	}

	type hashCount struct {
		FileHash string
		Cnt      int
	}
	var bCounts []hashCount
	if err := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Select("file_hash, COUNT(*) AS cnt").
		Where("tenant_id = ? AND knowledge_base_id = ?", Btenant, B).
		Group("file_hash").
		Find(&bCounts).Error; err != nil {
		return nil, err
	}

	// remaining[h] is how many copies of hash h in B are still unmatched.
	remaining := make(map[string]int, len(bCounts))
	for _, c := range bCounts {
		if c.FileHash != "" {
			remaining[c.FileHash] = c.Cnt
		}
	}

	knowledgeIDs := make([]string, 0)
	for _, row := range aRows {
		// NULL scans into "" here, so this also covers NULL hashes.
		if row.FileHash == "" {
			knowledgeIDs = append(knowledgeIDs, row.ID)
			continue
		}
		if remaining[row.FileHash] > 0 {
			remaining[row.FileHash]-- // matched by an existing copy in B
			continue
		}
		knowledgeIDs = append(knowledgeIDs, row.ID) // surplus copy in A
	}
	return knowledgeIDs, nil
}

// writesParseStatus reports whether a column name targets parse_status. GORM
// resolves both the column name and the Go field name to the same SET clause
// (schema.LookUpField checks FieldsByDBName, then FieldsByName, then the namer),
// so a guard that only recognises the column name is bypassed by a caller that
// writes the field name instead.
func writesParseStatus(column string) bool {
	return column == "parse_status" || column == "ParseStatus"
}

// writesParseStatusAny reports whether a multi-column write touches parse_status.
func writesParseStatusAny(values map[string]interface{}) bool {
	for column := range values {
		if writesParseStatus(column) {
			return true
		}
	}
	return false
}

func (r *knowledgeRepository) UpdateKnowledgeColumn(
	ctx context.Context,
	id string,
	column string,
	value interface{},
) error {
	if column == "error_message" {
		switch v := value.(type) {
		case string:
			value = common.CleanInvalidUTF8(v)
		case []byte:
			value = common.CleanInvalidUTF8(string(v))
		}
	}
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).Where("id = ?", id)
	if writesParseStatus(column) {
		query = query.Where("parse_status <> ?", types.ParseStatusDeleting)
	}
	res := query.Update(column, value)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		logger.Debugf(ctx, "update knowledge %s skipped: row is missing or claimed for deletion", id)
	}
	return nil
}

// UpdateKnowledgeColumns writes multiple columns in a single UPDATE so callers
// that flip related fields together (parse_status + error_message after
// dead-letter, for example) cannot leave the row half-updated when the second
// write fails.
func (r *knowledgeRepository) UpdateKnowledgeColumns(
	ctx context.Context,
	id string,
	values map[string]interface{},
) error {
	_, err := r.updateColumnsUnlessDeleting(ctx, id, values)
	return err
}

// UpdateKnowledgeColumnsUnlessDeleting writes the columns and reports whether
// the statement landed. false means the row is gone or a delete owns it, which
// is how a datasource replacement learns that restoring the previous source
// would be silently dropped.
func (r *knowledgeRepository) UpdateKnowledgeColumnsUnlessDeleting(
	ctx context.Context,
	id string,
	values map[string]interface{},
) (bool, error) {
	return r.updateColumnsUnlessDeleting(ctx, id, values)
}

func (r *knowledgeRepository) updateColumnsUnlessDeleting(
	ctx context.Context,
	id string,
	values map[string]interface{},
) (bool, error) {
	if len(values) == 0 {
		return true, nil
	}
	if value, ok := values["error_message"]; ok {
		switch v := value.(type) {
		case string:
			values["error_message"] = common.CleanInvalidUTF8(v)
		case []byte:
			values["error_message"] = common.CleanInvalidUTF8(string(v))
		}
	}
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).Where("id = ?", id)
	// Writing the status is the one column set that can undo a delete. The
	// callers that set it (an empty manual document, a datasource replacement
	// running while the user deletes the same document) have already checked or
	// never expected a concurrent claim, and their check cannot be atomic with
	// this statement. Keeping the guard in the WHERE clause means a row a delete
	// already owns is left alone instead of being pulled back to pending/failed.
	//
	// The whole statement carries the guard, not just the status column, so the
	// other columns in the same map stay consistent with it: either the caller's
	// view of the row is written or nothing is.
	if writesParseStatusAny(values) {
		query = query.Where("parse_status <> ?", types.ParseStatusDeleting)
	}
	res := query.Updates(values)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		logger.Debugf(ctx, "update knowledge %s skipped: row is missing or claimed for deletion", id)
		return false, nil
	}
	return true, nil
}

// UpdateActiveDeletingKnowledgeColumns only touches rows that are still visible
// to normal queries and have not moved out of the transient deleting state.
func (r *knowledgeRepository) UpdateActiveDeletingKnowledgeColumns(
	ctx context.Context,
	tenantID uint64,
	kbID, id string,
	values map[string]interface{},
) (bool, error) {
	if tenantID == 0 || kbID == "" || len(values) == 0 {
		return false, nil
	}
	// error_message is arbitrary failure text (a model API body, a docreader
	// error). PostgreSQL rejects invalid UTF-8 outright, so sanitising here is
	// what keeps the settle write from failing and stranding the row in
	// deleting. Same treatment as UpdateKnowledgeColumns.
	if value, ok := values["error_message"]; ok {
		switch v := value.(type) {
		case string:
			values["error_message"] = common.CleanInvalidUTF8(v)
		case []byte:
			values["error_message"] = common.CleanInvalidUTF8(string(v))
		}
	}
	result := r.db.WithContext(ctx).
		Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND id = ? AND parse_status = ?",
			tenantID,
			kbID,
			id,
			types.ParseStatusDeleting).
		Updates(values)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// FinalizeSubtask atomically decrements pending_subtasks_count and, when
// the counter reaches zero while parse_status is still 'finalizing',
// flips the row to 'completed' in the same statement so concurrent
// subtask completions can't race the promotion. Both this promotion and
// SetFinalizing clear error_message: a row that re-enters processing or
// finishes successfully must not keep displaying a failure from a
// previous attempt.
//
// A positive attempt fences the release against newer parse attempts; zero
// preserves legacy tasks that predate attempt tracking.
//
// Returns (newCount, promoted, error). promoted is true iff this caller
// was the one whose UPDATE flipped 'finalizing'→'completed'.
//
// The implementation is two statements (atomic decrement, then a guarded
// promote UPDATE) because GORM does not expose a portable RETURNING
// across PostgreSQL and SQLite. The promote UPDATE's WHERE clause
// (parse_status='finalizing' AND pending_subtasks_count=0) makes it
// safe to run from any number of concurrent callers — at most one wins.
// Both run in one transaction: a promote that failed after its decrement
// committed left the counter at zero with nobody left to promote the row.
func (r *knowledgeRepository) FinalizeSubtask(
	ctx context.Context, id string, attempt int,
) (int, bool, error) {
	var promoted bool
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Take the same write lock as SetFinalizing before reading the latest
		// attempt. A separate tracker check would race a newer counter seed.
		// The no-op UPDATE also acquires SQLite's writer lock before any read.
		if attempt > 0 {
			if err := tx.Model(&types.Knowledge{}).Where("id = ?", id).
				UpdateColumn("pending_subtasks_count", gorm.Expr("pending_subtasks_count")).Error; err != nil {
				return err
			}
			var latest int
			if err := tx.Model(&types.KnowledgeProcessingSpan{}).Where("knowledge_id = ?", id).
				Select("COALESCE(MAX(attempt), 0)").Scan(&latest).Error; err != nil {
				return err
			}
			if latest > attempt {
				return nil
			}
		}
		var err error
		promoted, err = finalizeSubtask(tx, id)
		return err
	})
	if err != nil {
		return 0, false, err
	}

	// 3) Best-effort re-read of the new count for diagnostics/return value
	//    only. This read may be replica-stale and is intentionally NOT used
	//    to decide whether to promote (see finalizeSubtask). A read failure here does
	//    not affect correctness, so we don't propagate it as an error.
	var snap struct {
		PendingSubtasksCount int `gorm:"column:pending_subtasks_count"`
	}
	if err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Select("pending_subtasks_count").
		Where("id = ?", id).Take(&snap).Error; err != nil {
		return 0, promoted, nil
	}
	return snap.PendingSubtasksCount, promoted, nil
}

// finalizeSubtask releases one finalizing slot on db, which may be a
// transaction: decrement, then promote when the counter reaches zero.
func finalizeSubtask(db *gorm.DB, id string) (bool, error) {
	now := time.Now()
	// 1) Atomic decrement, clamped at zero. The `pending_subtasks_count > 0`
	//    guard is purely a safety net for accounting bugs — under normal
	//    operation each subtask handler decrements at most once per task,
	//    so the counter cannot go negative.
	res := db.Model(&types.Knowledge{}).
		Where("id = ? AND pending_subtasks_count > 0", id).
		Updates(map[string]interface{}{
			"pending_subtasks_count": gorm.Expr("pending_subtasks_count - 1"),
			"updated_at":             now,
		})
	if res.Error != nil {
		return false, res.Error
	}

	// 2) Guarded promote. EVERY caller unconditionally attempts this after
	//    decrementing — we must NOT gate it on a separate SELECT of the
	//    counter. That read can be served by a lagging read-replica (or a
	//    stale connection snapshot) and return a non-zero value even after
	//    the counter has truly reached zero on the primary; if every caller
	//    trusts that stale read, NONE of them runs the promote and the row
	//    is stranded in `finalizing` forever (the observed "stuck
	//    pending_subtasks_count" bug). The promote is a WRITE, so it executes
	//    on the primary and its `pending_subtasks_count = 0` WHERE clause is
	//    the single authoritative, atomic check on the live row: only the
	//    caller whose decrement actually brought the counter to zero matches,
	//    and cancel/delete cannot be clobbered by a late promote.
	promoteRes := db.Model(&types.Knowledge{}).
		Where("id = ? AND parse_status = ? AND pending_subtasks_count = 0",
			id, types.ParseStatusFinalizing).
		Updates(map[string]interface{}{
			"parse_status":  types.ParseStatusCompleted,
			"error_message": "",
			"processed_at":  now,
			"updated_at":    now,
		})
	if promoteRes.Error != nil {
		return false, promoteRes.Error
	}
	promoted := promoteRes.RowsAffected > 0
	return promoted, nil
}

// MarkKnowledgeDeleting moves a row to 'deleting' when the caller's snapshot
// still matches. Rows already in 'deleting' are intentionally claimable again:
// such a row is a delete that failed midway, and refusing it would leave the
// user with a fake success until housekeeping rewrites it to 'failed'.
func (r *knowledgeRepository) MarkKnowledgeDeleting(
	ctx context.Context, before *types.Knowledge, errMsg string,
) (bool, error) {
	if before == nil || before.ID == "" {
		return false, nil
	}
	res := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND parse_status = ?",
			before.ID, before.TenantID, before.KnowledgeBaseID, before.ParseStatus).
		Updates(map[string]interface{}{
			"parse_status":  types.ParseStatusDeleting,
			"error_message": errMsg,
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ClaimKnowledgeForDeletion is the set form of MarkKnowledgeDeleting: it claims
// every row still in expectedStatus and reports how many it moved.
//
// It exists for the request path, where a delete covering a whole knowledge
// base would otherwise run one UPDATE per document. The compare-and-set moves
// from per-row results into the WHERE clause: rows that changed status in the
// meantime are simply not claimed, exactly as a per-row miss would leave them,
// and the worker replans and classifies them.
//
// The rows of a soft-deleted document are deliberately not claimable: the
// compare-and-set runs under the default scope, so a row another delete already
// removed is never matched whatever its status reads — including the 'failed'
// status a successful delete settles it to, which is exactly what a retried
// delete claims. Claiming it would hand the housekeeping sweep a zombie it did
// not create.
func (r *knowledgeRepository) ClaimKnowledgeForDeletion(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	expectedStatus string,
	ids []string,
	errMsg string,
) (int64, error) {
	if tenantID == 0 || kbID == "" || expectedStatus == "" || len(ids) == 0 {
		return 0, nil
	}
	// No Unscoped here on purpose: a removed row may still read 'failed' from the
	// delete that settled it, and that is the status a retried delete claims. The
	// default scope is what keeps an invisible row out of a new claim.
	res := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parse_status = ? AND id IN ?",
			tenantID, kbID, expectedStatus, ids).
		Updates(map[string]interface{}{
			"parse_status":  types.ParseStatusDeleting,
			"error_message": errMsg,
			"updated_at":    time.Now(),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// inFlightParseStatuses are the parse states that may still own queued or
// running work for a knowledge. 'deleting' is deliberately absent: it belongs
// to the delete path, whose sweep only recognises that status.
var inFlightParseStatuses = []string{
	types.ParseStatusPending,
	types.ParseStatusProcessing,
	types.ParseStatusFinalizing,
}

// MarkKnowledgeCancelled moves a row to 'cancelled' under a compare-and-set on
// the current parse status. Callers must not write the status blindly: the row
// may have moved on to 'deleting' between their read and this write, and
// overwriting that would strand it outside the delete sweep.
func (r *knowledgeRepository) MarkKnowledgeCancelled(
	ctx context.Context, tenantID uint64, id string, values map[string]interface{},
) (bool, error) {
	if tenantID == 0 || id == "" {
		return false, nil
	}
	updates := make(map[string]interface{}, len(values)+1)
	for column, value := range values {
		if column == "parse_status" {
			// The target status is this method's contract, not a caller choice.
			continue
		}
		updates[column] = value
	}
	if message, ok := updates["error_message"].(string); ok {
		updates["error_message"] = common.CleanInvalidUTF8(message)
	}
	updates["parse_status"] = types.ParseStatusCancelled

	res := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("id = ? AND tenant_id = ? AND parse_status IN ?", id, tenantID, inFlightParseStatuses).
		Updates(updates)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// ListCancelledKnowledgeIDsAfter pages through one knowledge base's cancelled
// rows in ascending primary-key order. The cleanup task resumes with the last
// ID it saw, so a run that stopped on its size cap neither skips rows nor
// depends on a queue position that shifts while it works.
func (r *knowledgeRepository) ListCancelledKnowledgeIDsAfter(
	ctx context.Context, tenantID uint64, kbID, afterID string, limit int,
) ([]string, error) {
	if tenantID == 0 || kbID == "" || limit <= 0 {
		return nil, nil
	}
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parse_status = ?",
			tenantID, kbID, types.ParseStatusCancelled)
	if afterID != "" {
		query = query.Where("id > ?", afterID)
	}
	ids := make([]string, 0, limit)
	if err := query.Order("id").Limit(limit).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return ids, nil
}

// SetFinalizing atomically transitions a row from 'processing' to
// 'finalizing' and seeds pending_subtasks_count. Used by
// KnowledgePostProcess.Handle as the single durable handoff between
// the synchronous parse stage and the asynchronous enrichment fan-out.
//
// The transition is conditional on parse_status='processing' so a row
// that the user cancelled / deleted between ProcessDocument finishing
// and post-process starting will NOT get hijacked into finalizing.
// Returns whether the transition happened.
func (r *knowledgeRepository) SetFinalizing(
	ctx context.Context, id string, expectedSubtasks int,
) (bool, error) {
	if expectedSubtasks < 0 {
		expectedSubtasks = 0
	}
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("id = ? AND parse_status = ?", id, types.ParseStatusProcessing).
		Updates(map[string]interface{}{
			"parse_status":           types.ParseStatusFinalizing,
			"pending_subtasks_count": expectedSubtasks,
			"error_message":          "",
			"updated_at":             now,
		})
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CompleteProcessingWithoutSubtasks is the zero-enrichment counterpart of
// SetFinalizing. Keep the state check and completion fields in one write so a
// concurrent cancel/delete or duplicate delivery cannot be overwritten.
func (r *knowledgeRepository) CompleteProcessingWithoutSubtasks(ctx context.Context, id string) (bool, error) {
	now := time.Now()
	res := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("id = ? AND parse_status = ?", id, types.ParseStatusProcessing).
		Updates(map[string]interface{}{
			"parse_status":           types.ParseStatusCompleted,
			"summary_status":         types.SummaryStatusNone,
			"pending_subtasks_count": 0,
			"error_message":          "",
			"processed_at":           now,
			"updated_at":             now,
		})
	return res.RowsAffected > 0, res.Error
}

// CountKnowledgeByKnowledgeBaseID counts the number of knowledge items in a knowledge base
func (r *knowledgeRepository) CountKnowledgeByKnowledgeBaseID(
	ctx context.Context,
	tenantID uint64,
	kbID string,
) (int64, error) {
	var count int64
	// Mirror the document list's view (applyKnowledgeListFilter): rows
	// mid-deletion are hidden there, so counting them here is what produced
	// the "4 documents, 3 listed" ghost on the KB card (issues #3338/#3345).
	err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ? AND parse_status <> ?",
			tenantID, kbID, types.ParseStatusDeleting).
		Count(&count).Error
	return count, err
}

// CountAllKnowledgeByKnowledgeBaseID counts every non-soft-deleted row,
// including deleting entries whose external index cleanup may have failed.
func (r *knowledgeRepository) CountAllKnowledgeByKnowledgeBaseID(
	ctx context.Context, tenantID uint64, kbID string,
) (int64, error) {
	var count int64
	err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Count(&count).Error
	return count, err
}

// CountKnowledgeByStatus counts the number of knowledge items with the specified parse status
func (r *knowledgeRepository) CountKnowledgeByStatus(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	parseStatuses []string,
) (int64, error) {
	if len(parseStatuses) == 0 {
		return 0, nil
	}

	var count int64
	query := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("tenant_id = ? AND knowledge_base_id = ?", tenantID, kbID).
		Where("parse_status IN ?", parseStatuses)

	if err := query.Count(&count).Error; err != nil {
		return 0, err
	}

	return count, nil
}

// SearchKnowledge searches knowledge items by keyword across the tenant
// If keyword is empty, returns recent files
// Only returns documents from document-type knowledge bases (excludes FAQ)
// Returns (results, hasMore, error)
// FindByMetadataKey finds a knowledge item by a key-value pair in the metadata JSON column.
// Uses Postgres jsonb operator: metadata->>'key' = 'value'.
func (r *knowledgeRepository) FindByMetadataKey(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	key string,
	value string,
) (*types.Knowledge, error) {
	var knowledge types.Knowledge
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID).
		Where("metadata->>? = ?", key, value).
		First(&knowledge).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &knowledge, nil
}

// FindByMetadataKeyPrefix finds knowledge items whose metadata[key] starts with
// the given prefix. Used to sweep an external node's attachment sub-items on re-sync.
func (r *knowledgeRepository) FindByMetadataKeyPrefix(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	key string,
	prefix string,
) ([]*types.Knowledge, error) {
	escaped := escapeLikeKeyword(prefix)
	var items []*types.Knowledge
	// The JSON key is embedded as a SQL literal (metadata->>'external_id'), NOT a
	// bind parameter. PostgreSQL only uses the expression index
	// idx_knowledges_kb_metadata_external_id (built on the literal expression
	// (metadata->>'external_id')) when that exact expression appears in the query;
	// a bound metadata->>$1 is a structurally different expression the planner
	// cannot match, so it would silently fall back to a heap scan. key is an
	// internal, caller-supplied field name (always "external_id"); single-quotes
	// are doubled defensively so the literal is always well-formed.
	//
	// The prefix pattern stays a bind parameter: an unnamed prepared statement is
	// custom-planned with the actual value, so LIKE 'prefix%' still extracts the
	// prefix and drives the index. The explicit ESCAPE '\' keeps backslash-escaped
	// wildcards (e.g. \_) literal on both PostgreSQL and SQLite.
	keyExpr := "metadata->>'" + strings.ReplaceAll(key, "'", "''") + "'"
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID).
		Where(keyExpr+" LIKE ? ESCAPE ?", escaped+"%", `\`).
		Find(&items).Error
	if err != nil {
		return nil, err
	}
	return items, nil
}

// FindByDataSourceExternalID locates a synced knowledge item without allowing
// identical external IDs from two data sources to collide in one knowledge base.
func (r *knowledgeRepository) FindByDataSourceExternalID(
	ctx context.Context,
	tenantID uint64,
	kbID, dataSourceID, externalID string,
) (*types.Knowledge, error) {
	var knowledge types.Knowledge
	err := r.db.WithContext(ctx).
		Where("tenant_id = ? AND knowledge_base_id = ? AND deleted_at IS NULL", tenantID, kbID).
		Where("metadata->>'datasource_id' = ? AND metadata->>'external_id' = ?", dataSourceID, externalID).
		First(&knowledge).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &knowledge, nil
}

// HardDeleteKnowledge physically removes a knowledge row. Call it AFTER
// DeleteKnowledge's soft-delete cascade so sync-internal deletions never
// become tombstones that block a later re-sync of the same external item.
func (r *knowledgeRepository) HardDeleteKnowledge(ctx context.Context, tenantID uint64, id string) error {
	return r.db.Unscoped().WithContext(ctx).
		Where("tenant_id = ? AND id = ?", tenantID, id).
		Delete(&types.Knowledge{}).Error
}

// HardDeleteKnowledgeList is the batch counterpart of HardDeleteKnowledge.
func (r *knowledgeRepository) HardDeleteKnowledgeList(ctx context.Context, tenantID uint64, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return r.db.Unscoped().WithContext(ctx).
		Where("tenant_id = ? AND id IN ?", tenantID, ids).
		Delete(&types.Knowledge{}).Error
}

func (r *knowledgeRepository) SearchKnowledge(
	ctx context.Context,
	tenantID uint64,
	keyword string,
	offset, limit int,
	fileTypes []string,
) ([]*types.Knowledge, bool, error) {
	// Use raw query to properly map knowledge_base_name
	type KnowledgeWithKBName struct {
		types.Knowledge
		KnowledgeBaseName string `gorm:"column:knowledge_base_name"`
	}

	var results []KnowledgeWithKBName
	query := r.db.WithContext(ctx).
		Table("knowledges").
		Select("knowledges.*, knowledge_bases.name as knowledge_base_name").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = knowledges.knowledge_base_id").
		Where("knowledges.tenant_id = ?", tenantID).
		Where("knowledge_bases.type = ?", types.KnowledgeBaseTypeDocument).
		Where("knowledges.deleted_at IS NULL")

	// If keyword is provided, filter by file_name or title (case-insensitive).
	if keyword != "" {
		escaped := strings.ToLower(escapeLikeKeyword(keyword))
		query = query.Where(
			"(LOWER(knowledges.file_name) LIKE ? ESCAPE ? OR LOWER(knowledges.title) LIKE ? ESCAPE ?)",
			"%"+escaped+"%", likeEscapeChar, "%"+escaped+"%", likeEscapeChar,
		)
	}

	// If fileTypes is provided, filter by file extension or type
	if len(fileTypes) > 0 {
		seen := make(map[string]bool)
		var uniquePatterns []string
		includeURL := false
		for _, ft := range fileTypes {
			ft = strings.ToLower(strings.TrimPrefix(ft, "."))
			if ft == "url" || ft == "html" {
				includeURL = true
				continue
			}
			pattern := "%." + ft
			if !seen[pattern] {
				seen[pattern] = true
				uniquePatterns = append(uniquePatterns, pattern)
			}
			// Handle common aliases
			var aliases []string
			switch ft {
			case "xlsx":
				aliases = []string{"%.xls"}
			case "xls":
				aliases = []string{"%.xlsx"}
			case "docx":
				aliases = []string{"%.doc", "%.wps"}
			case "doc":
				aliases = []string{"%.docx", "%.wps"}
			case "wps":
				aliases = []string{"%.docx", "%.doc"}
			case "jpg":
				aliases = []string{"%.jpeg", "%.png"}
			case "jpeg":
				aliases = []string{"%.jpg", "%.png"}
			case "png":
				aliases = []string{"%.jpg", "%.jpeg"}
			}
			for _, alias := range aliases {
				if !seen[alias] {
					seen[alias] = true
					uniquePatterns = append(uniquePatterns, alias)
				}
			}
		}
		var orConditions []string
		var args []interface{}
		for _, p := range uniquePatterns {
			orConditions = append(orConditions, "LOWER(knowledges.file_name) LIKE ?")
			args = append(args, p)
		}
		if includeURL {
			orConditions = append(orConditions, "knowledges.type = ?")
			args = append(args, "url")
		}
		if len(orConditions) > 0 {
			query = query.Where("("+strings.Join(orConditions, " OR ")+")", args...)
		}
	}

	// Fetch limit+1 to check if there are more results
	err := query.Order("knowledges.created_at DESC").
		Offset(offset).
		Limit(limit + 1).
		Scan(&results).Error
	if err != nil {
		return nil, false, err
	}

	// Check if there are more results
	hasMore := len(results) > limit
	if hasMore {
		results = results[:limit]
	}

	// Convert to []*types.Knowledge
	knowledges := make([]*types.Knowledge, len(results))
	for i, r := range results {
		k := r.Knowledge
		k.KnowledgeBaseName = r.KnowledgeBaseName
		knowledges[i] = &k
	}
	return knowledges, hasMore, nil
}

// SearchKnowledgeInScopes searches knowledge items by keyword within the given (tenant_id, kb_id) scopes (e.g. own + shared KBs).
func (r *knowledgeRepository) SearchKnowledgeInScopes(
	ctx context.Context,
	scopes []types.KnowledgeSearchScope,
	keyword string,
	offset, limit int,
	fileTypes []string,
) ([]*types.Knowledge, bool, int64, error) {
	if len(scopes) == 0 {
		return nil, false, 0, nil
	}

	type KnowledgeWithKBName struct {
		types.Knowledge
		KnowledgeBaseName string `gorm:"column:knowledge_base_name"`
	}

	placeholders := make([]string, len(scopes))
	args := make([]interface{}, 0, len(scopes)*2)
	for i, s := range scopes {
		placeholders[i] = "(?,?)"
		args = append(args, s.TenantID, s.KBID)
	}
	scopeCondition := "(knowledges.tenant_id, knowledges.knowledge_base_id) IN (" + strings.Join(placeholders, ",") + ")"

	query := r.db.WithContext(ctx).
		Table("knowledges").
		Select("knowledges.*, knowledge_bases.name as knowledge_base_name").
		Joins("JOIN knowledge_bases ON knowledge_bases.id = knowledges.knowledge_base_id AND knowledge_bases.tenant_id = knowledges.tenant_id").
		Where(scopeCondition, args...).
		Where("knowledge_bases.type = ?", types.KnowledgeBaseTypeDocument).
		Where("knowledges.deleted_at IS NULL")

	if keyword != "" {
		escaped := strings.ToLower(escapeLikeKeyword(keyword))
		query = query.Where(
			"(LOWER(knowledges.file_name) LIKE ? ESCAPE ? OR LOWER(knowledges.title) LIKE ? ESCAPE ?)",
			"%"+escaped+"%", likeEscapeChar, "%"+escaped+"%", likeEscapeChar,
		)
	}

	if len(fileTypes) > 0 {
		seen := make(map[string]bool)
		var uniquePatterns []string
		includeURL := false
		for _, ft := range fileTypes {
			ft = strings.ToLower(strings.TrimPrefix(ft, "."))
			if ft == "url" || ft == "html" {
				includeURL = true
				continue
			}
			pattern := "%." + ft
			if !seen[pattern] {
				seen[pattern] = true
				uniquePatterns = append(uniquePatterns, pattern)
			}
			var aliases []string
			switch ft {
			case "xlsx":
				aliases = []string{"%.xls"}
			case "xls":
				aliases = []string{"%.xlsx"}
			case "docx":
				aliases = []string{"%.doc", "%.wps"}
			case "doc":
				aliases = []string{"%.docx", "%.wps"}
			case "wps":
				aliases = []string{"%.docx", "%.doc"}
			case "jpg":
				aliases = []string{"%.jpeg", "%.png"}
			case "jpeg":
				aliases = []string{"%.jpg", "%.png"}
			case "png":
				aliases = []string{"%.jpg", "%.jpeg"}
			}
			for _, alias := range aliases {
				if !seen[alias] {
					seen[alias] = true
					uniquePatterns = append(uniquePatterns, alias)
				}
			}
		}
		var orConditions []string
		var ftArgs []interface{}
		for _, p := range uniquePatterns {
			orConditions = append(orConditions, "LOWER(knowledges.file_name) LIKE ?")
			ftArgs = append(ftArgs, p)
		}
		if includeURL {
			orConditions = append(orConditions, "knowledges.type = ?")
			ftArgs = append(ftArgs, "url")
		}
		if len(orConditions) > 0 {
			query = query.Where("("+strings.Join(orConditions, " OR ")+")", ftArgs...)
		}
	}

	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, false, 0, err
	}

	var results []KnowledgeWithKBName
	err := query.Order("knowledges.created_at DESC").
		Offset(offset).
		Limit(limit + 1).
		Scan(&results).Error
	if err != nil {
		return nil, false, 0, err
	}

	hasMore := len(results) > limit
	if hasMore {
		results = results[:limit]
	}

	knowledges := make([]*types.Knowledge, len(results))
	for i, r := range results {
		k := r.Knowledge
		k.KnowledgeBaseName = r.KnowledgeBaseName
		knowledges[i] = &k
	}
	return knowledges, hasMore, total, nil
}

// ListIDsByTagIDs returns all knowledge IDs that have any of the specified tag IDs (OR semantics)
func (r *knowledgeRepository) ListIDsByTagIDs(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	tagIDs []string,
) ([]string, error) {
	if len(tagIDs) == 0 {
		return nil, nil
	}
	var ids []string
	err := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Joins("JOIN knowledge_tag_relations ktr ON knowledges.id = ktr.knowledge_id").
		Where("knowledges.tenant_id = ? AND knowledges.knowledge_base_id = ? AND ktr.tag_id IN (?)",
			tenantID, kbID, tagIDs).
		Distinct("knowledges.id").
		Pluck("knowledges.id", &ids).Error
	return ids, err
}
