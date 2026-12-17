package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"strconv"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/database/dialect"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// KnowledgeIndexStore binds the SQL-visible chunk set, storage accounting and
// the durable handoff to the same database. Vector writes never run under a DB lock.
type KnowledgeIndexStore interface {
	CheckpointMovedParse(ctx context.Context, before, after *types.Knowledge,
		root *types.KnowledgeProcessingSpan, setAttempt func(int) error) error
	AdoptLegacyParse(ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan) (int, error)
	IsAdoptedLegacyAttempt(ctx context.Context, id string, attempt int) (bool, error)
	AllowLegacyPostProcess(ctx context.Context, id string, attempt int) (bool, error)
	InstallFileSource(ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan,
		values map[string]any) (FileRetirement, error)
	RestoreFileSource(ctx context.Context, k *types.Knowledge, path string, attempt int, values map[string]any) error
	BeginReparse(ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan,
		overrides *types.KnowledgeProcessOverrides) error
	CancelParse(ctx context.Context, k *types.Knowledge, attempt int, values map[string]any) error
	FailExhaustedParse(ctx context.Context, k *types.Knowledge, attempt int, message string) (bool, error)
	SaveParseProgress(ctx context.Context, k *types.Knowledge, attempt int) (bool, error)
	SaveAttemptSummary(ctx context.Context, k *types.Knowledge, attempt int,
		create *types.Chunk, updates []*types.Chunk) (bool, error)
	WithAttemptMutation(ctx context.Context, id string, attempt int, mutate func() error) error
	RetireImages(ctx context.Context, id string, attempt int, remove func()) error
	FailPendingParse(ctx context.Context, k *types.Knowledge, attempt int) error
	PublishTableChunks(ctx context.Context, k *types.Knowledge, attempt int, chunks []*types.Chunk) (bool, error)
	StartImage(ctx context.Context, p *types.ImageMultimodalPayload) (bool, error)
	ReleaseImage(ctx context.Context, p types.ImageMultimodalPayload) error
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

// withChunkTx wraps the whole publication callback in a chunk-DB transaction
// when the workspace owns a dedicated workspace store. Applying it to the entire
// callback matters: chunk writes and main-DB writes are interleaved (quota,
// parse status, task handoff), so committing the chunk transaction early would
// leave orphan rows when a later main-DB statement fails. The chunk transaction
// commits after every statement in apply succeeds and before the outer main-DB
// commit; the main-DB row lock is held throughout, so publishers stay serial.
// Unbound workspaces receive the main transaction as chunkTx: no behaviour change.
func (r *knowledgeRepository) withChunkTx(
	ctx context.Context, tx *gorm.DB, tenantID uint64, apply func(*gorm.DB) error,
) error {
	if r.router == nil {
		return apply(tx)
	}
	db, dedicated, err := r.router.Dedicated(ctx, tenantID)
	if err != nil {
		return err
	}
	if !dedicated {
		return apply(tx)
	}
	return db.WithContext(ctx).Transaction(apply)
}

// withPublicationTx is the single entry point for publication transactions.
// It hands the callback both the main-DB transaction (metadata, quota, task
// handoff) and the chunk-DB transaction (or the same tx when unbound), so a
// caller only needs to pick the right handle per statement.
func (r *knowledgeRepository) withPublicationTx(
	ctx context.Context, tenantID uint64, apply func(*gorm.DB, *gorm.DB) error,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return r.withChunkTx(ctx, tx, tenantID, func(chunkTx *gorm.DB) error {
			return apply(tx, chunkTx)
		})
	})
}

// withParseOwner serializes with new roots, cancel, deletion and other deliveries.
// A duplicate worker must not regress finalizing or a published processing row.
func (r *knowledgeRepository) withParseOwner(ctx context.Context, k *types.Knowledge, attempt int,
	apply func(*gorm.DB, *gorm.DB, *types.Knowledge) error,
) error {
	return r.withPublicationTx(ctx, k.TenantID, func(tx, chunkTx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, k.ID, attempt)
		if err != nil || !valid {
			return err
		}
		allowed := []string{types.ParseStatusPending, types.ParseStatusProcessing, types.ParseStatusFailed}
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
		matches, err := sameParseSource(k, &current)
		if err != nil || !matches {
			return err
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
		return apply(tx, chunkTx, &current)
	})
}

// BeginReparse commits the new attempt, pending status and Wiki cleanup
// under the same locks. A cancellation can never land between these writes.
func (r *knowledgeRepository) BeginReparse(
	ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan,
	overrides *types.KnowledgeProcessOverrides,
) error {
	defer r.lockLiteImages(k.ID)()
	if root.KnowledgeID != k.ID {
		return errors.New("parse root does not belong to document")
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		spans := knowledgeSpanRepository{db: tx}
		if err := spans.CreateRoot(ctx, root, k); err != nil {
			return err
		}
		if err := retireWikiIngest(ctx, tx, k); err != nil {
			return err
		}
		values := map[string]any{
			"parse_status": types.ParseStatusPending, "pending_subtasks_count": 0,
			"error_message": "", "updated_at": time.Now().UTC(),
		}
		if overrides != nil {
			// The locked row owns the manual body and unrelated metadata.
			// Merge only the requested settings after validating the revision.
			var current types.Knowledge
			if err := tx.Select("metadata").Where("id = ? AND tenant_id = ?", k.ID, k.TenantID).
				Take(&current).Error; err != nil {
				return err
			}
			if err := current.SetProcessOverrides(overrides); err != nil {
				return err
			}
			values["metadata"] = current.Metadata
		}
		if err := tx.Model(&types.Knowledge{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Updates(values).Error; err != nil {
			return err
		}
		_, err := spans.CancelOpenSpansBeforeAttempt(ctx, k.ID, root.Attempt,
			"ATTEMPT_SUPERSEDED", "superseded by a newer parse attempt")
		return err
	})
}

// CancelParse removes the Wiki slot under the same fence as the cancellation.
// Queue cleanup outside SQL must use the captured attempt as its upper bound.
func (r *knowledgeRepository) CancelParse(
	ctx context.Context, k *types.Knowledge, attempt int, values map[string]any,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, k.ID, attempt)
		if err != nil {
			return err
		}
		if !valid {
			return errors.New("parse changed before cancellation")
		}
		res := tx.Model(&types.Knowledge{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Where("parse_status NOT IN ?", []string{
				types.ParseStatusCompleted, types.ParseStatusFailed, types.ParseStatusDeleting,
			}).Updates(values)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("knowledge changed before cancellation")
		}
		return retireWikiIngest(ctx, tx, k)
	})
}

// FailExhaustedParse preserves an unacknowledged handoff even on the last
// broker delivery. Recovery will enqueue it again with a fresh task ID.
func (r *knowledgeRepository) FailExhaustedParse(
	ctx context.Context, k *types.Knowledge, attempt int, message string,
) (bool, error) {
	failed := false
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockDeliveryAttempt(tx, k.ID, attempt)
		if err != nil || !valid {
			return err
		}
		q := tx.Model(&types.Knowledge{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Where("parse_status = ? AND updated_at = ?", k.ParseStatus, k.UpdatedAt)
		res := ExcludePendingPostProcess(q).Updates(map[string]any{
			"parse_status": types.ParseStatusFailed, "error_message": common.CleanInvalidUTF8(message),
		})
		failed = res.RowsAffected == 1
		return res.Error
	})
	return failed && err == nil, err
}

// FailPendingParse does not downgrade a delivery that actually reached a worker.
func (r *knowledgeRepository) FailPendingParse(ctx context.Context, k *types.Knowledge, attempt int) error {
	return r.withParseOwner(ctx, k, attempt, func(tx, chunkTx *gorm.DB, current *types.Knowledge) error {
		return tx.Model(current).Where("parse_status = ?", types.ParseStatusPending).Updates(map[string]any{
			"parse_status": types.ParseStatusFailed, "error_message": common.CleanInvalidUTF8(k.ErrorMessage),
		}).Error
	})
}

// FileRetirement captures exactly the old source's assets before another
// replacement can publish to the same document ID.
type FileRetirement struct {
	Applied   bool
	ChunkIDs  []string
	ImageInfo []string
}

// InstallFileSource retires the previous file immediately, unlike an in-place
// reparse. Never run document-wide cleanup after releasing this lock.
func (r *knowledgeRepository) InstallFileSource(
	ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan, values map[string]any,
) (FileRetirement, error) {
	var retired FileRetirement
	defer r.lockLiteImages(k.ID)()
	if root.KnowledgeID != k.ID {
		return retired, errors.New("parse root does not belong to replaced document")
	}
	err := r.withPublicationTx(ctx, k.TenantID, func(tx, chunkTx *gorm.DB) error {
		spans := knowledgeSpanRepository{db: tx}
		if err := spans.CreateRoot(ctx, root, k); err != nil {
			return err
		}
		// CreateRoot locked and checked the path and source. Heartbeats
		// change updated_at during uploads. Compare the actual upload inputs
		// and debit the size visible now, not the pre-upload snapshot.
		var current types.Knowledge
		if err := tx.Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?",
			k.TenantID, k.KnowledgeBaseID, k.ID).Take(&current).Error; err != nil {
			return err
		}
		if current.FileHash != k.FileHash || current.FileName != k.FileName ||
			current.FolderPath != k.FolderPath || current.Title != k.Title ||
			current.EmbeddingModelID != k.EmbeddingModelID || !bytes.Equal(current.Metadata, k.Metadata) {
			return errors.New("source changed during file replacement")
		}
		values["storage_size"] = 0
		values["description"] = ""
		values["profile"] = nil
		values["summary_status"] = types.SummaryStatusNone
		if err := retireWikiIngest(ctx, tx, k); err != nil {
			return err
		}
		values["processed_at"] = nil
		values["pending_subtasks_count"] = 0
		res := tx.Model(&types.Knowledge{}).
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND file_path = ?",
				k.ID, k.TenantID, k.KnowledgeBaseID, k.FilePath).Updates(values)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("source changed during file replacement")
		}
		if err := chunkTx.Model(&types.Chunk{}).
			Where("tenant_id = ? AND knowledge_id = ? AND image_info <> ''", k.TenantID, k.ID).
			Pluck("image_info", &retired.ImageInfo).Error; err != nil {
			return err
		}
		if err := retireIndexChunks(ctx, chunkTx, k, &retired.ChunkIDs); err != nil {
			return err
		}
		if err := applyIndexStorageDelta(tx, k.TenantID, -current.StorageSize); err != nil {
			return err
		}
		_, err := spans.CancelOpenSpansBeforeAttempt(ctx, k.ID, root.Attempt,
			"ATTEMPT_SUPERSEDED", "superseded by a replaced file")
		retired.Applied = err == nil
		return err
	})
	return retired, err
}

// RestoreFileSource may undo only the installation that failed to enqueue.
// A new reparse can own the very same path.
func (r *knowledgeRepository) RestoreFileSource(
	ctx context.Context, k *types.Knowledge, path string, attempt int, values map[string]any,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockCurrentAttempt(tx, k.ID, attempt)
		if err != nil {
			return err
		}
		if !valid {
			return errors.New("file replacement superseded")
		}
		res := tx.Model(&types.Knowledge{}).
			Where("id = ? AND tenant_id = ? AND knowledge_base_id = ? AND file_path = ?",
				k.ID, k.TenantID, k.KnowledgeBaseID, path).
			Where("parse_status IN ?", []string{types.ParseStatusPending, types.ParseStatusFailed}).
			Updates(values)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("source changed during file replacement")
		}
		return nil
	})
}

func retireIndexChunks(ctx context.Context, chunkTx *gorm.DB, k *types.Knowledge, ids *[]string) error {
	if err := chunkTx.Model(&types.Chunk{}).Where("tenant_id = ? AND knowledge_id = ?", k.TenantID, k.ID).
		Pluck("id", ids).Error; err != nil {
		return err
	}
	return (&chunkRepository{db: chunkTx}).DeleteChunksByKnowledgeID(ctx, k.TenantID, k.ID)
}

func applyIndexStorageDelta(tx *gorm.DB, tenantID uint64, delta int64) error {
	if delta == 0 {
		return nil
	}
	q := tx.Model(&types.Tenant{}).Where("id = ?", tenantID)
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
	return nil
}

// Wiki ingest is keyed by document, not attempt. Scrub it only while the
// pending transition still owns the document. Retracts must survive.
func retireWikiIngest(ctx context.Context, tx *gorm.DB, k *types.Knowledge) error {
	return (&taskPendingOpsRepository{db: tx}).DeleteByDedupKey(ctx, types.TypeWikiIngest,
		types.TaskScopeKnowledgeBase, k.KnowledgeBaseID, k.ID, "ingest")
}

// Lite has one process and a single SQLite writer. The resource catalog
// itself needs that writer to release bindings, so use bounded local locks
// for the gap between checking the attempt and deleting the image bytes.
var (
	liteImageLocks [256]sync.Mutex
	liteImageSeed  = maphash.MakeSeed()
)

func (r *knowledgeRepository) lockLiteImages(id string) func() {
	if !dialect.IsSQLite(r.db) {
		return func() {}
	}
	lock := &liteImageLocks[maphash.String(liteImageSeed, id)%uint64(len(liteImageLocks))]
	lock.Lock()
	return lock.Unlock
}

// RetireImages prevents a new parse from reusing a content-addressed handle
// while the previous attempt is releasing the same document's binding.
func (r *knowledgeRepository) RetireImages(ctx context.Context, id string, attempt int, remove func()) error {
	if !dialect.IsSQLite(r.db) {
		return r.WithAttemptMutation(ctx, id, attempt, func() error {
			remove()
			return nil
		})
	}
	defer r.lockLiteImages(id)()
	latest, err := (&knowledgeSpanRepository{db: r.db}).LatestAttempt(ctx, id)
	if err == nil && latest == attempt {
		remove()
	}
	return err
}

// Graph nodes and image bindings are keyed by document ID. Keep the attempt fence until
// each bounded mutation finishes so a newer root cannot publish in between.
func (r *knowledgeRepository) WithAttemptMutation(
	ctx context.Context, id string, attempt int, mutate func() error,
) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		valid, err := lockDeliveryAttempt(tx, id, attempt)
		if err != nil || !valid {
			return err
		}
		return mutate()
	})
}

// SaveAttemptSummary prevents a late LLM response (including a retryable
// failure) from overwriting the replacement document's profile.
func (r *knowledgeRepository) SaveAttemptSummary(
	ctx context.Context, k *types.Knowledge, attempt int, create *types.Chunk, updates []*types.Chunk,
) (bool, error) {
	saved := false
	err := r.withPublicationTx(ctx, k.TenantID, func(tx, chunkTx *gorm.DB) error {
		valid, err := lockDeliveryAttempt(tx, k.ID, attempt)
		if err != nil || !valid {
			return err
		}
		res := tx.Model(&types.Knowledge{}).
			Where("tenant_id = ? AND knowledge_base_id = ? AND id = ?", k.TenantID, k.KnowledgeBaseID, k.ID).
			Updates(map[string]any{
				"description": k.Description, "profile": k.Profile,
				"summary_status": k.SummaryStatus, "updated_at": k.UpdatedAt,
			})
		if res.Error != nil || res.RowsAffected != 1 {
			return res.Error
		}
		if create != nil {
			if create.TenantID != k.TenantID || create.KnowledgeID != k.ID ||
				create.KnowledgeBaseID != k.KnowledgeBaseID || create.ChunkType != types.ChunkTypeSummary {
				return errors.New("summary chunk does not belong to published document")
			}
			if err := (&chunkRepository{db: chunkTx}).CreateChunks(ctx, []*types.Chunk{create}); err != nil {
				return err
			}
		}
		for _, c := range updates {
			// Save would insert a missing chunk, reviving a retired summary.
			res := chunkTx.Model(&types.Chunk{}).
				Where("tenant_id = ? AND knowledge_base_id = ?", k.TenantID, k.KnowledgeBaseID).
				Where("knowledge_id = ?", k.ID).
				Where("id = ? AND chunk_type = ?", c.ID, types.ChunkTypeSummary).
				Updates(map[string]any{
					"content": c.Content, "source_content": c.SourceContent,
					"is_enabled": c.IsEnabled, "updated_at": c.UpdatedAt,
				})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errors.New("summary chunk changed during refresh")
			}
		}
		saved = true
		return nil
	})
	return saved && err == nil, err
}

// SaveParseProgress only updates worker-owned columns. A stale worker must not
// restore old source metadata, quota, enablement or a user-edited title.
func (r *knowledgeRepository) SaveParseProgress(
	ctx context.Context, k *types.Knowledge, attempt int,
) (bool, error) {
	// A moved or pre-upgrade worker can enter without BeginReparse.
	if k.ParseStatus == types.ParseStatusProcessing {
		defer r.lockLiteImages(k.ID)()
	}
	saved := false
	err := r.withParseOwner(ctx, k, attempt, func(tx, chunkTx *gorm.DB, current *types.Knowledge) error {
		values := map[string]any{
			"parse_status": k.ParseStatus, "error_message": common.CleanInvalidUTF8(k.ErrorMessage),
			"updated_at": time.Now().UTC(),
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
	err := r.withParseOwner(ctx, k, attempt, func(tx, chunkTx *gorm.DB, current *types.Knowledge) error {
		if current.ParseStatus != types.ParseStatusProcessing {
			return nil
		}
		for _, c := range chunks {
			if c == nil || c.TenantID != k.TenantID || c.KnowledgeID != k.ID ||
				c.KnowledgeBaseID != k.KnowledgeBaseID {
				return errors.New("chunk does not belong to published document")
			}
		}
		if err := retireIndexChunks(ctx, chunkTx, k, &result.Retired); err != nil {
			return err
		}
		repo := chunkRepository{db: chunkTx}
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
		if err := applyIndexStorageDelta(tx, k.TenantID, result.StorageDelta); err != nil {
			return err
		}
		values := map[string]any{
			"storage_size": k.StorageSize, "parse_status": k.ParseStatus, "summary_status": k.SummaryStatus,
			"enable_status": k.EnableStatus, "embedding_model_id": k.EmbeddingModelID,
			"description": k.Description, "profile": k.Profile,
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

// AdoptLegacyParse decides ownership under the same lock as CreateRoot.
// A pre-upgrade retry can reuse its adopted root, but must never allocate a
// newer attempt over a task that already has an explicit version.
func (r *knowledgeRepository) AdoptLegacyParse(
	ctx context.Context, k *types.Knowledge, root *types.KnowledgeProcessingSpan,
) (int, error) {
	var attempt int
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockParseAttempt(tx, k.ID); err != nil {
			return err
		}
		var latest types.KnowledgeProcessingSpan
		if err := tx.Select("attempt", "metadata").
			Where("knowledge_id = ? AND kind = ?", k.ID, types.SpanKindRoot).
			Order("attempt DESC").Limit(1).Find(&latest).Error; err != nil {
			return err
		}
		if latest.Metadata["versioned_handoff"] == true {
			if latest.Metadata["adopted_legacy"] == true {
				attempt = latest.Attempt
			}
			return nil
		}
		spans := knowledgeSpanRepository{db: tx}
		if root.Metadata == nil {
			root.Metadata = types.JSONMap{}
		}
		root.Metadata["adopted_legacy"] = true
		if err := spans.CreateRoot(ctx, root, k); err != nil {
			return err
		}
		attempt = root.Attempt
		_, err := spans.CancelOpenSpansBeforeAttempt(ctx, k.ID, attempt,
			"ATTEMPT_SUPERSEDED", "superseded by a legacy parse")
		return err
	})
	return attempt, err
}

// IsAdoptedLegacyAttempt reports whether attempt was created by AdoptLegacyParse
// for a pre-upgrade task whose queued payload carried attempt=0.
func (r *knowledgeRepository) IsAdoptedLegacyAttempt(ctx context.Context, id string, attempt int) (bool, error) {
	var root types.KnowledgeProcessingSpan
	err := r.db.WithContext(ctx).Select("metadata").Where("knowledge_id = ? AND attempt = ? AND kind = ?",
		id, attempt, types.SpanKindRoot).Limit(1).Find(&root).Error
	return root.Metadata["adopted_legacy"] == true, err
}

// AllowLegacyPostProcess prevents a pre-upgrade task from borrowing a
// versioned root while it is still building a replacement index.
func (r *knowledgeRepository) AllowLegacyPostProcess(ctx context.Context, id string, attempt int) (bool, error) {
	var root types.KnowledgeProcessingSpan
	err := r.db.WithContext(ctx).Select("metadata").Where("knowledge_id = ? AND attempt = ? AND kind = ?",
		id, attempt, types.SpanKindRoot).Limit(1).Find(&root).Error
	return root.Metadata["versioned_handoff"] != true, err
}

// Unversioned deliveries can finish pre-upgrade work only. Recheck under
// the root lock even if a service already checked before doing slow work.
func lockDeliveryAttempt(tx *gorm.DB, id string, attempt int) (bool, error) {
	if attempt > 0 {
		return lockCurrentAttempt(tx, id, attempt)
	}
	if err := lockParseAttempt(tx, id); err != nil {
		return false, err
	}
	ctx := tx.Statement.Context
	latest, err := (&knowledgeSpanRepository{db: tx}).LatestAttempt(ctx, id)
	if err != nil || latest == 0 {
		return err == nil, err
	}
	return (&knowledgeRepository{db: tx}).AllowLegacyPostProcess(ctx, id, latest)
}

// commitPostProcess acknowledges the outbox entry in the same transaction as
// the processing -> finalizing/completed CAS. An enqueue ACK alone cannot
// guarantee delivery, particularly when Lite restarts with an empty queue.
func commitPostProcess(db *gorm.DB, id string, attempt int, apply func(*gorm.DB) (bool, error)) (bool, error) {
	var promoted bool
	err := db.Transaction(func(tx *gorm.DB) error {
		valid, err := lockDeliveryAttempt(tx, id, attempt)
		if err != nil || !valid {
			return err
		}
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
	// A backlogged delivery may take a newer waiting lease. Always issue a new
	// epoch on start, including to the newest delivery. No queued payload can
	// then acknowledge the worker's slot or bypass its in-flight deadline.
	now := time.Now().UTC()
	var claimed types.TaskPendingOp
	q := pendingImages(r.db.WithContext(ctx), *p).Model(&claimed)
	res := q.Clauses(clause.Returning{Columns: []clause.Column{{Name: "claim_epoch"}, {Name: "fail_count"}}}).
		Where("id = ? AND claim_epoch >= ? AND (claimed_at IS NULL OR claimed_at <= ?)",
			p.PendingOpID, p.ClaimEpoch, now).
		Where(`EXISTS (SELECT 1 FROM knowledges k WHERE k.id = ? AND k.tenant_id = ?
        AND k.knowledge_base_id = ? AND k.deleted_at IS NULL AND k.parse_status = ?)`,
			p.KnowledgeID, p.TenantID, p.KnowledgeBaseID, types.ParseStatusProcessing).
		UpdateColumns(map[string]any{
			"claimed_at": now.Add(30 * time.Minute), "claim_epoch": gorm.Expr("claim_epoch + 1"),
		})
	if res.RowsAffected == 1 {
		p.ClaimEpoch = claimed.ClaimEpoch
		p.PriorFailures = claimed.FailCount
	}
	return res.RowsAffected == 1, res.Error
}

// ReleaseImage allows a broker retry immediately. A crash instead leaves the
// slot leased until recovery. Count failed executions, never time in the queue.
func (r *knowledgeRepository) ReleaseImage(ctx context.Context, p types.ImageMultimodalPayload) error {
	return pendingImages(r.db.WithContext(ctx), p).
		Where("id = ? AND claim_epoch = ?", p.PendingOpID, p.ClaimEpoch).
		UpdateColumns(map[string]any{
			"claimed_at": time.Now().UTC(), "claim_epoch": gorm.Expr("claim_epoch + 1"),
			"fail_count": gorm.Expr("fail_count + 1"),
		}).Error
}

// A pre-upgrade image may be halfway through OCR when a new parse starts.
// Check its source again under the publication lock, including older payloads
// that carry no attempt. Their original fan-in still lives in Redis.
func lockImageAttempt(tx, chunkTx *gorm.DB, p types.ImageMultimodalPayload) (bool, error) {
	if p.PendingOpID != 0 {
		return lockCurrentAttempt(tx, p.KnowledgeID, p.Attempt)
	}
	if err := lockParseAttempt(tx, p.KnowledgeID); err != nil {
		return false, err
	}
	ctx := tx.Statement.Context
	latest, err := (&knowledgeSpanRepository{db: tx}).LatestAttempt(ctx, p.KnowledgeID)
	if err != nil || (p.Attempt > 0 && latest != p.Attempt) {
		return false, err
	}
	allowed, err := (&knowledgeRepository{db: tx}).AllowLegacyPostProcess(ctx, p.KnowledgeID, latest)
	if err != nil || !allowed || p.ChunkID == "" {
		return allowed, err
	}
	var parents int64
	err = chunkTx.Model(&types.Chunk{}).
		Where("id = ? AND knowledge_id = ? AND knowledge_base_id = ? AND tenant_id = ?",
			p.ChunkID, p.KnowledgeID, p.KnowledgeBaseID, p.TenantID).Count(&parents).Error
	return parents == 1, err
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
	err := r.withPublicationTx(ctx, p.TenantID, func(tx, chunkTx *gorm.DB) error {
		valid, err := lockImageAttempt(tx, chunkTx, p)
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
		if p.PendingOpID != 0 {
			res := pendingImages(tx, p).Where("id = ? AND claim_epoch = ?", p.PendingOpID, p.ClaimEpoch).
				Delete(&types.TaskPendingOp{})
			if res.Error != nil || res.RowsAffected == 0 {
				return res.Error
			}
		}
		for _, c := range chunks {
			if c == nil || c.TenantID != p.TenantID || c.KnowledgeID != p.KnowledgeID ||
				c.KnowledgeBaseID != p.KnowledgeBaseID || c.ParentChunkID != p.ChunkID {
				return errors.New("image chunk does not belong to pending task")
			}
		}
		if len(chunks) > 0 {
			if err := (&chunkRepository{db: chunkTx}).CreateChunks(ctx, chunks); err != nil {
				return err
			}
		}
		if p.PendingOpID == 0 {
			applied = true
			return nil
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
	err := r.withPublicationTx(ctx, k.TenantID, func(tx, chunkTx *gorm.DB) error {
		valid, err := lockDeliveryAttempt(tx, k.ID, attempt)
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
		matches, err := sameParseSource(k, &current)
		if err != nil || !matches {
			return err
		}
		var count int64
		if err := chunkTx.Model(&types.Chunk{}).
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
		if err := (&chunkRepository{db: chunkTx}).CreateChunks(ctx, chunks); err != nil {
			return err
		}
		applied = true
		return nil
	})
	return applied, err
}
