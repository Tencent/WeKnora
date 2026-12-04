package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type (
	strictTableReviewResolutionKey struct{}
	strictTableReviewResolution    struct{ KB, ReviewID string }
)

// ResumeStrictWikiTableReview resolves only the exact administrator-reviewed
// block, retaining all original operations, generation results and an audit.
func ResumeStrictWikiTableReview(
	ctx context.Context,
	repo interfaces.WikiPageRepository,
	kb string,
	expected time.Time,
	reviewID string,
) error {
	r, ok := repo.(*wikiPageRepository)
	if !ok {
		return ErrWikiCheckpointUnavailable
	}
	tenant, ok := types.TenantIDFromContext(ctx)
	if !ok || expected.IsZero() {
		return ErrWikiPageConflict
	}
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var anchor struct{ ID string }
		if err := tx.Table("knowledge_bases").Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id").
			Where("id=? AND tenant_id=? AND deleted_at IS NULL", kb, tenant).Take(&anchor).Error; err != nil {
			return err
		}
		block, err := ReadWikiProcessingBlock(ctx, NewWikiPageRepository(tx), kb)
		if err != nil {
			return err
		}
		if block == nil || block.Reason != "strict_table_review_required" ||
			(!block.CheckedAt.Equal(expected) || reviewID == "" || reviewID != block.ReviewID) {
			return ErrWikiPageConflict
		}
		actor, _ := types.UserIDFromContext(ctx)
		audit, _ := json.Marshal(map[string]any{
			"reason": block.Reason, "blocked_at": block.CheckedAt, "review_id": block.ReviewID,
			"resolved_at": time.Now().UTC(), "actor_id": actor,
			"review_metadata_v1": block.StrictReview,
		})
		if err := tx.Create(&types.TaskPendingOp{
			TenantID: tenant, TaskType: "wiki:table_review", Scope: "wiki_table_review_audit", ScopeID: kb,
			Op: "resolved", DedupKey: block.ReviewID, Payload: audit,
			EnqueuedAt: time.Now().UTC(),
		}).Error; err != nil {
			return err
		}
		grant := strictTableReviewResolution{KB: kb, ReviewID: reviewID}
		resolvedCtx := context.WithValue(ctx, strictTableReviewResolutionKey{}, grant)
		return WriteWikiProcessingBlock(resolvedCtx, NewWikiPageRepository(tx), tenant, kb, "")
	})
}
