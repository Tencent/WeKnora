package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	wikiReviewAuditScope   = "wiki_table_review_audit"
	wikiReviewInlineLimit  = 32
	wikiReviewCaptureLimit = 256
)

func strictReviewReferenceKey(ref types.WikiStrictReviewReference) string {
	ref.RetentionStatus = ""
	return wikiDigest(ref)
}

// This is retained-result integrity evidence, not source/publication authority.
func strictReviewCheckpointRetained(tx *gorm.DB, ref types.WikiStrictReviewReference) bool {
	_, ok := strictReviewCheckpointInput(tx, ref)
	return ok
}

func strictReviewCheckpointInput(
	tx *gorm.DB, ref types.WikiStrictReviewReference,
) (*WikiCheckpointInput, bool) {
	if len(ref.CheckpointKey) != 64 || len(ref.ResultSHA256) != 64 {
		return nil, false
	}
	var row wikiCheckpointRow
	if err := privateWikiCheckpointDB(tx).Table("wiki_generation_checkpoints").
		Where("checkpoint_key=? AND tenant_id=? AND knowledge_base_id=?",
			ref.CheckpointKey, ref.TenantID, ref.KnowledgeBaseID).Take(&row).Error; err != nil {
		return nil, false
	}
	var input WikiCheckpointInput
	var result WikiCheckpointResult
	valid := (row.State == "generated" || row.State == "persistence_pending") &&
		row.ResultSHA256 == ref.ResultSHA256 &&
		json.Unmarshal(row.InputFingerprints, &input) == nil && wikiDigest(input) == ref.CheckpointKey &&
		input.TenantID == ref.TenantID && input.KnowledgeBaseID == ref.KnowledgeBaseID &&
		input.PageSlug == ref.ProtectedSlug && input.PageID == ref.GenerationInputPageID &&
		input.PageRevision == ref.GenerationInputVersion && input.PageETag == ref.GenerationInputETag &&
		input.SourceSetFingerprint == ref.SourceSetFingerprint &&
		json.Unmarshal(row.ResultJSON, &result) == nil && wikiDigest(result) == row.ResultSHA256 &&
		result.Content != ""
	return &input, valid
}

// RecordStrictWikiTableReview is called after every page/checkpoint transaction
// has ended. The existing KB lock serializes immutable evidence and block CAS;
// audit rows never enter a scheduler, claim, settlement or model-call lane.
func RecordStrictWikiTableReview(
	ctx context.Context, repo interfaces.WikiPageRepository, tenant uint64, kb string, cause error,
) error {
	r, ok := repo.(*wikiPageRepository)
	if !ok {
		return ErrWikiCheckpointUnavailable
	}
	currentTenant, hasTenant := types.TenantIDFromContext(ctx)
	if !hasTenant || currentTenant != tenant || tenant == 0 {
		return ErrWikiCheckpointConflict
	}
	refs := strictWikiReviewReferences(cause)
	unassociated := len(refs) == 0 || len(refs) > wikiReviewCaptureLimit
	if len(refs) > wikiReviewCaptureLimit {
		refs = refs[:wikiReviewCaptureLimit]
	}
	return privateWikiCheckpointDB(r.db.WithContext(ctx)).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ ID string }
		lock := tx.Table("knowledge_bases").Select("id").
			Where("id=? AND tenant_id=? AND deleted_at IS NULL", kb, tenant)
		if tx.Name() == "postgres" {
			lock = lock.Clauses(clause.Locking{Strength: "UPDATE"})
		}
		if err := lock.Take(&anchor).Error; err != nil {
			return err
		}
		var row types.TaskPendingOp
		err := tx.Where("scope=? AND scope_id=? AND task_type=?", wikiStateScope, kb, "wiki:state").
			Take(&row).Error
		fresh := errors.Is(err, gorm.ErrRecordNotFound)
		if err != nil && !fresh {
			return err
		}
		var block WikiProcessingBlock
		payload := map[string]json.RawMessage{}
		if !fresh {
			if json.Unmarshal(row.Payload, &block) != nil || json.Unmarshal(row.Payload, &payload) != nil {
				return ErrWikiCheckpointUnavailable
			}
		}
		meta := block.StrictReview
		newEpisode := block.Reason != "strict_table_review_required" || meta == nil || meta.Version != 1 ||
			uuid.Validate(meta.GroupID) != nil
		if newEpisode {
			meta = &types.WikiStrictReviewMetadata{
				Version: 1, GroupID: uuid.NewString(), References: []types.WikiStrictReviewReference{},
				UnassociatedRefusals: block.Reason == "strict_table_review_required",
			}
		}
		changed := fresh || newEpisode || (unassociated && !meta.UnassociatedRefusals)
		meta.UnassociatedRefusals = meta.UnassociatedRefusals || unassociated
		for _, ref := range refs {
			if ref.TenantID != tenant || ref.KnowledgeBaseID != kb {
				return ErrWikiCheckpointConflict
			}
			key := meta.GroupID + ":" + strictReviewReferenceKey(ref)
			var existing int64
			err := tx.Model(&types.TaskPendingOp{}).Where(
				"tenant_id=? AND task_type=? AND scope=? AND scope_id=? AND "+
					"op='evidence' AND dedup_key=?",
				tenant, "wiki:table_review", wikiReviewAuditScope, kb, key).Count(&existing).Error
			if err != nil {
				return err
			}
			if existing > 0 {
				continue
			}
			ref.RetentionStatus = "unavailable"
			if strictReviewCheckpointRetained(tx, ref) {
				ref.RetentionStatus = "retained"
			}
			encoded, err := json.Marshal(ref)
			if err != nil {
				return err
			}
			if err := tx.Create(&types.TaskPendingOp{
				TenantID: tenant, TaskType: "wiki:table_review",
				Scope: wikiReviewAuditScope, ScopeID: kb,
				Op: "evidence", DedupKey: key, Payload: encoded, EnqueuedAt: time.Now().UTC(),
			}).Error; err != nil {
				return err
			}
			meta.ReferenceCount++
			if len(meta.References) < wikiReviewInlineLimit {
				meta.References = append(meta.References, ref)
			}
			changed = true
		}
		if !changed {
			return nil
		}
		if !fresh {
			if err := tx.Create(&types.TaskPendingOp{
				TenantID: tenant, TaskType: "wiki:table_review",
				Scope: wikiReviewAuditScope, ScopeID: kb,
				Op: "snapshot", DedupKey: uuid.NewString(),
				Payload:    append(json.RawMessage(nil), row.Payload...),
				EnqueuedAt: time.Now().UTC(),
			}).Error; err != nil {
				return err
			}
		}
		meta.Overflow = meta.ReferenceCount > len(meta.References) || unassociated
		now := time.Now().UTC()
		values := map[string]any{
			"reason": "strict_table_review_required", "review_id": uuid.NewString(),
			"checked_at": now, "retry_after": now.Add(10 * time.Minute), "review_metadata_v1": meta,
		}
		for key, value := range values {
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			payload[key] = encoded
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if fresh {
			return tx.Create(&types.TaskPendingOp{
				TenantID: tenant, TaskType: "wiki:state", Scope: wikiStateScope, ScopeID: kb,
				Op: "blocked", DedupKey: kb, Payload: encoded, EnqueuedAt: now,
			}).Error
		}
		return tx.Model(&types.TaskPendingOp{}).Where("id=? AND tenant_id=?", row.ID, tenant).
			Updates(map[string]any{"op": "blocked", "payload": encoded}).Error
	})
}
