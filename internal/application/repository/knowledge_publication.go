package repository

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// KnowledgeIndexStore binds the SQL-visible chunk set, storage accounting and
// the durable handoff to the same database. Vector writes never run under a DB lock.
type KnowledgeIndexStore interface {
	CheckpointMovedParse(ctx context.Context, before, after *types.Knowledge,
		root *types.KnowledgeProcessingSpan, setAttempt func(int) error) error
	AllowLegacyPostProcess(ctx context.Context, id string, attempt int) (bool, error)
	SwapFileSource(ctx context.Context, k *types.Knowledge, path string, values map[string]any) error
	SaveParseProgress(ctx context.Context, k *types.Knowledge, attempt int, replaced bool) (bool, error)
	FailPendingParse(ctx context.Context, k *types.Knowledge, attempt int) error
	PublishTableChunks(ctx context.Context, k *types.Knowledge, attempt int, chunks []*types.Chunk) (bool, error)
	StartImage(ctx context.Context, p *types.ImageMultimodalPayload) (bool, error)
	FinishImage(ctx context.Context, p types.ImageMultimodalPayload,
		chunks []*types.Chunk) (*types.TaskPendingOp, bool, error)
	PublishKnowledgeIndex(ctx context.Context, k *types.Knowledge, attempt int,
		chunks []*types.Chunk, pending *types.TaskPendingOp, images []*types.TaskPendingOp,
		downloadedPath string) (IndexPublication, error)
}

// CheckpointMovedParse must advance the transfer checkpoint and the root
// together. A separate span heartbeat changes updated_at and defeats the
// checkpoint CAS. A losing transfer must not supersede the winner's task.
func (r *knowledgeRepository) CheckpointMovedParse(
	ctx context.Context,
	before, after *types.Knowledge,
	root *types.KnowledgeProcessingSpan,
	setAttempt func(int) error,
) error {
	if root.KnowledgeID != before.ID {
		return errors.New("parse root does not belong to moved document")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		spans := knowledgeSpanRepository{db: tx}
		if err := spans.CreateRoot(ctx, root, before); err != nil {
			return err
		}
		if err := setAttempt(root.Attempt); err != nil {
			return err
		}
		if err := (&knowledgeRepository{db: tx}).UpdateKnowledgeForTransfer(ctx, before, after); err != nil {
			return err
		}
		_, err := spans.CancelOpenSpansBeforeAttempt(ctx, before.ID, root.Attempt,
			"ATTEMPT_SUPERSEDED", "superseded by a moved document")
		return err
	})
}

// IndexPublication describes the SQL swap and the exact index entries safe to retire.
type IndexPublication struct {
	Applied      bool
	Retired      []string
	StorageDelta int64
}

func lockCurrentAttempt(tx *gorm.DB, id string, attempt int) (bool, error) {
	if err := lockParseAttempt(tx, id); err != nil {
		return false, err
	}
	latest, err := (&knowledgeSpanRepository{db: tx}).LatestAttempt(tx.Statement.Context, id)
	return latest == attempt, err
}

// withParseOwner serializes with new roots, cancel, deletion and other deliveries.
// A duplicate worker must not regress finalizing or a published processing row.
func (r *knowledgeRepository) withParseOwner(ctx context.Context, k *types.Knowledge, attempt int,
	apply func(*gorm.DB, *types.Knowledge) error,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, k.ID, attempt)
		if err != nil || !valid {
			return err
		}
		allowed := []string{types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFailed}
		if k.ParseStatus == types.ParseStatusPending {
			// Only a user-requested reparse can reopen a terminal row.
			allowed = append(
				allowed,
				types.ParseStatusCompleted,
				types.ParseStatusFinalizing,
				types.ParseStatusCancelled,
			)
		}
		var current types.Knowledge
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Where("parse_status IN ?", allowed).
			Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.FilePath != k.FilePath || current.Source != k.Source {
			return nil
		}
		var count int64
		if err := tx.Model(&types.TaskPendingOp{}).
			Where("tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ? AND dedup_key = ?",
				k.TenantID, types.TypeKnowledgePostProcess, types.TaskScopeKnowledge, k.ID, strconv.Itoa(attempt)).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		return apply(tx, &current)
	})
}

// FailPendingParse does not downgrade a delivery that actually reached a worker.
func (r *knowledgeRepository) FailPendingParse(ctx context.Context, k *types.Knowledge, attempt int) error {
	return r.withParseOwner(ctx, k, attempt, func(tx *gorm.DB, current *types.Knowledge) error {
		return tx.Model(current).Where("parse_status = ?", types.ParseStatusPending).Updates(map[string]any{
			"parse_status": types.ParseStatusFailed, "error_message": common.CleanInvalidUTF8(k.ErrorMessage),
		}).Error
	})
}

// SwapFileSource fences both installing and rolling back a replacement. A
// late failure must never restore an old path over a later replacement.
func (r *knowledgeRepository) SwapFileSource(
	ctx context.Context, k *types.Knowledge, path string, values map[string]any,
) error {
	q := r.db.WithContext(ctx).Model(&types.Knowledge{}).
		Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND file_path = ?",
			k.ID, k.TenantID, k.KnowledgeBaseID, path)
	if path == k.FilePath {
		q = q.Where("updated_at = ?", k.UpdatedAt)
	} else {
		q = q.Where("parse_status IN ?", []string{types.ParseStatusPending, types.ParseStatusFailed})
	}
	res := q.Updates(values)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errors.New("source changed during file replacement")
	}
	return nil
}

// SaveParseProgress only updates worker-owned columns. A stale worker must not
// restore old source metadata, quota, enablement or a user-edited title.
func (r *knowledgeRepository) SaveParseProgress(
	ctx context.Context, k *types.Knowledge, attempt int, replaced bool,
) (bool, error) {
	saved := false
	err := r.withParseOwner(ctx, k, attempt, func(tx *gorm.DB, current *types.Knowledge) error {
		values := map[string]any{
			"parse_status": k.ParseStatus, "error_message": common.CleanInvalidUTF8(k.ErrorMessage),
			"updated_at": time.Now().UTC(),
		}
		if k.ParseStatus == types.ParseStatusPending {
			values["pending_subtasks_count"] = 0
			if replaced {
				values["storage_size"] = k.StorageSize
				values["description"] = ""
				values["processed_at"] = nil
				values["embedding_model_id"] = k.EmbeddingModelID
			}
		}
		// Preserve user edits while filling in previously missing URL metadata.
		if k.ParseStatus == types.ParseStatusProcessing {
			if current.Type == "url" && (current.Title == "" || current.Title == current.Source) && k.Title != "" {
				values["title"] = k.Title
			}
			if current.Type == "file_url" && current.FileType == "" && k.FileType != "" {
				values["file_type"] = k.FileType
				if current.FileName == "" {
					values["file_name"] = k.FileName
				}
			}
		}
		res := tx.Model(current).Updates(values)
		saved = res.RowsAffected == 1
		return res.Error
	})
	return saved, err
}

// PublishKnowledgeIndex switches from old to new UUIDs only after all windows
// have been indexed. On a failed COMMIT the outcome may be ambiguous, so Applied
// stays true if the callback finished: never compensate possibly live UUIDs.
func (r *knowledgeRepository) PublishKnowledgeIndex(
	ctx context.Context,
	k *types.Knowledge,
	attempt int,
	chunks []*types.Chunk,
	pending *types.TaskPendingOp,
	images []*types.TaskPendingOp,
	downloadedPath string,
) (IndexPublication, error) {
	var result IndexPublication
	err := r.withParseOwner(ctx, k, attempt, func(tx *gorm.DB, current *types.Knowledge) error {
		if current.ParseStatus != types.ParseStatusProcessing {
			return nil
		}
		for _, c := range chunks {
			if c == nil || c.TenantID != k.TenantID || c.KnowledgeID != k.ID ||
				c.KnowledgeBaseID != k.KnowledgeBaseID {
				return errors.New("chunk does not belong to published document")
			}
		}
		if err := tx.Model(&types.Chunk{}).Where("tenant_id = ? AND knowledge_id = ?", k.TenantID, k.ID).
			Pluck("id", &result.Retired).Error; err != nil {
			return err
		}
		repo := chunkRepository{db: tx}
		if err := repo.DeleteChunksByKnowledgeID(ctx, k.TenantID, k.ID); err != nil {
			return err
		}
		// Superseded-row GC compares replacement.created_at to old.deleted_at.
		now := time.Now().UTC()
		for _, c := range chunks {
			c.CreatedAt = now
			c.UpdatedAt = now
		}
		if err := repo.CreateChunks(ctx, chunks); err != nil {
			return fmt.Errorf("publish chunks: %w", err)
		}
		result.StorageDelta = k.StorageSize - current.StorageSize
		if delta := result.StorageDelta; delta != 0 {
			q := tx.Model(&types.Tenant{}).Where("id = ?", k.TenantID)
			if delta > 0 {
				q = q.Where("storage_quota <= 0 OR storage_used + ? <= storage_quota", delta)
			}
			res := q.UpdateColumn("storage_used",
				gorm.Expr("CASE WHEN storage_used + ? < 0 THEN 0 ELSE storage_used + ? END", delta, delta))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errors.New("tenant missing or storage quota exceeded during publication")
			}
		}
		values := map[string]any{
			"storage_size": k.StorageSize, "parse_status": k.ParseStatus, "summary_status": k.SummaryStatus,
			"enable_status": k.EnableStatus, "embedding_model_id": k.EmbeddingModelID, "description": k.Description,
			"processed_at": k.ProcessedAt, "updated_at": now, "error_message": k.ErrorMessage,
		}
		if k.Type == "file_url" && downloadedPath != "" {
			values["file_path"] = downloadedPath
			k.FilePath = downloadedPath
		}
		if err := tx.Model(current).Updates(values).Error; err != nil {
			return err
		}
		if pending != nil {
			pending.TaskType = types.TypeKnowledgePostProcess
			pending.TenantID = k.TenantID
			pending.Scope = types.TaskScopeKnowledge
			pending.ScopeID = k.ID
			pending.Op = "publish"
			if len(images) > 0 {
				pending.Op = "await_images"
				for _, img := range images {
					img.TaskType = types.TypeImageMultimodal
					img.TenantID = k.TenantID
					img.Scope = types.TaskScopeKnowledge
					img.ScopeID = k.ID
					img.Op = "image"
					img.DedupKey = strconv.Itoa(attempt)
					img.EnqueuedAt = now
					img.ClaimedAt = &now
				}
				if err := tx.CreateInBatches(images, 100).Error; err != nil {
					return fmt.Errorf("record image tasks: %w", err)
				}
			}
			pending.DedupKey = strconv.Itoa(attempt)
			pending.EnqueuedAt = now
			// Give the publishing worker time to retire the graph before replay.
			pending.ClaimedAt = &now
			if err := tx.Create(pending).Error; err != nil {
				return fmt.Errorf("record post-process handoff: %w", err)
			}
		}
		result.Applied = true
		return nil
	})
	return result, err
}

// AllowLegacyPostProcess prevents a pre-upgrade task from borrowing a
// versioned root while it is still building a replacement index.
func (r *knowledgeRepository) AllowLegacyPostProcess(ctx context.Context, id string, attempt int) (bool, error) {
	var root types.KnowledgeProcessingSpan
	err := r.db.WithContext(ctx).Select("metadata").Where("knowledge_id = ? AND attempt = ? AND kind = ?",
		id, attempt, types.SpanKindRoot).Limit(1).Find(&root).Error
	return root.Metadata["versioned_handoff"] != true, err
}

// commitPostProcess acknowledges the outbox entry in the same transaction as
// the processing -> finalizing/completed CAS. An enqueue ACK alone cannot
// guarantee delivery, particularly when Lite restarts with an empty queue.
func commitPostProcess(db *gorm.DB, id string, attempt int, apply func(*gorm.DB) (bool, error)) (bool, error) {
	var promoted bool
	err := db.Transaction(func(tx *gorm.DB) error {
		if attempt > 0 {
			valid, err := lockCurrentAttempt(tx, id, attempt)
			if err != nil || !valid {
				return err
			}
		}
		var err error
		promoted, err = apply(tx)
		if err != nil || !promoted || attempt <= 0 {
			return err
		}
		return tx.Where("task_type = ? AND scope = ? AND scope_id = ? AND op = ? AND dedup_key = ?",
			types.TypeKnowledgePostProcess, types.TaskScopeKnowledge, id, "publish", strconv.Itoa(attempt)).
			Delete(&types.TaskPendingOp{}).Error
	})
	return promoted && err == nil, err
}

// ExcludePendingPostProcess keeps the startup reset and stalled-work sweep
// from failing documents whose current attempt still has a durable handoff.
func ExcludePendingPostProcess(q *gorm.DB) *gorm.DB {
	return q.Where(`NOT (parse_status = ? AND EXISTS (
   SELECT 1 FROM task_pending_ops AS pending
   WHERE pending.task_type = ? AND pending.scope = ? AND pending.op IN ('publish','await_images')
   AND pending.scope_id = knowledges.id AND pending.tenant_id = knowledges.tenant_id
   AND pending.dedup_key = CAST(COALESCE((SELECT MAX(attempt) FROM knowledge_processing_spans
       WHERE knowledge_id = knowledges.id),0) AS TEXT)
 ))`, types.ParseStatusProcessing, types.TypeKnowledgePostProcess, types.TaskScopeKnowledge)
}

func pendingImages(db *gorm.DB, p types.ImageMultimodalPayload) *gorm.DB {
	return db.Model(&types.TaskPendingOp{}).Where(
		"tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ? AND dedup_key = ? AND op = ?",
		p.TenantID, types.TypeImageMultimodal, types.TaskScopeKnowledge,
		p.KnowledgeID, strconv.Itoa(p.Attempt), "image")
}

// StartImage fences replays and extends the delivery lease over the image
// handler's 30-minute timeout. Older deliveries must not drain the new lease.
func (r *knowledgeRepository) StartImage(ctx context.Context, p *types.ImageMultimodalPayload) (bool, error) {
	// A broker backlog may outlast several delivery leases. A queued copy can
	// take the current lease until a worker actually starts that delivery.
	now := time.Now().UTC()
	var claimed types.TaskPendingOp
	q := pendingImages(r.db.WithContext(ctx), *p).Model(&claimed)
	res := q.Clauses(clause.Returning{Columns: []clause.Column{{Name: "claim_epoch"}}}).
		Where("id = ? AND (claim_epoch = ? OR (claim_epoch > ? AND claimed_at <= ?))",
			p.PendingOpID, p.ClaimEpoch, p.ClaimEpoch, now).
		Where(`EXISTS (SELECT 1 FROM knowledges k WHERE k.id = ? AND k.tenant_id = ?
        AND k.knowledge_base_id = ? AND k.deleted_at IS NULL AND k.parse_status = ?)`,
			p.KnowledgeID, p.TenantID, p.KnowledgeBaseID, types.ParseStatusProcessing).
		UpdateColumn("claimed_at", now.Add(30*time.Minute))
	if res.RowsAffected == 1 {
		p.ClaimEpoch = claimed.ClaimEpoch
	}
	return res.RowsAffected == 1, res.Error
}

// FinishImage deletes exactly one durable slot. The last one makes the
// existing post-process op deliverable in the same transaction.
func (r *knowledgeRepository) FinishImage(
	ctx context.Context,
	p types.ImageMultimodalPayload,
	chunks []*types.Chunk,
) (*types.TaskPendingOp, bool, error) {
	var ready *types.TaskPendingOp
	applied := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, p.KnowledgeID, p.Attempt)
		if err != nil || !valid {
			return err
		}
		var current types.Knowledge
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND parse_status = ?",
				p.KnowledgeID, p.TenantID, p.KnowledgeBaseID, types.ParseStatusProcessing).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		res := pendingImages(tx, p).Where("id = ? AND claim_epoch = ?", p.PendingOpID, p.ClaimEpoch).
			Delete(&types.TaskPendingOp{})
		if res.Error != nil || res.RowsAffected == 0 {
			return res.Error
		}
		for _, c := range chunks {
			if c == nil || c.TenantID != p.TenantID || c.KnowledgeID != p.KnowledgeID ||
				c.KnowledgeBaseID != p.KnowledgeBaseID || c.ParentChunkID != p.ChunkID {
				return errors.New("image chunk does not belong to pending task")
			}
		}
		if len(chunks) > 0 {
			if err := (&chunkRepository{db: tx}).CreateChunks(ctx, chunks); err != nil {
				return err
			}
		}
		var count int64
		if err := pendingImages(tx, p).Count(&count).Error; err != nil || count > 0 {
			applied = err == nil
			return err
		}
		var op types.TaskPendingOp
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND task_type = ? AND scope = ? AND scope_id = ? AND dedup_key = ? AND op = ?",
				p.TenantID, types.TypeKnowledgePostProcess, types.TaskScopeKnowledge,
				p.KnowledgeID, strconv.Itoa(p.Attempt), "await_images").
			Take(&op).Error
		if err != nil {
			return err
		}
		if err := tx.Model(&op).
			Updates(map[string]any{"op": "publish", "claimed_at": time.Now().UTC()}).
			Error; err != nil {
			return err
		}
		ready = &op
		applied = true
		return nil
	})
	return ready, applied, err
}

// PublishTableChunks accepts at most one set of generated table chunks for
// the active index. A later reparse or a concurrent duplicate may win first.
func (r *knowledgeRepository) PublishTableChunks(
	ctx context.Context,
	k *types.Knowledge,
	attempt int,
	chunks []*types.Chunk,
) (bool, error) {
	applied := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, k.ID, attempt)
		if err != nil || !valid {
			return err
		}
		var current types.Knowledge
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Where("parse_status IN ?", []string{
				types.ParseStatusProcessing, types.ParseStatusFinalizing, types.ParseStatusCompleted,
			}).
			Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.FilePath != k.FilePath || current.Source != k.Source {
			return nil
		}
		var count int64
		if err := tx.Model(&types.Chunk{}).
			Where("tenant_id = ? AND knowledge_id = ? AND chunk_type IN ?", k.TenantID, k.ID,
				[]types.ChunkType{
					types.ChunkTypeTableSummary,
					types.ChunkTypeTableColumn,
				}).
			Count(&count).
			Error; err != nil ||
			count > 0 {
			return err
		}
		for _, c := range chunks {
			if c == nil || c.TenantID != k.TenantID || c.KnowledgeBaseID != k.KnowledgeBaseID ||
				c.KnowledgeID != k.ID {
				return errors.New("table chunk does not belong to published document")
			}
		}
		if err := (&chunkRepository{db: tx}).CreateChunks(ctx, chunks); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}
