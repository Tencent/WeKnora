package repository

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (r *masteryRepository) BumpCitationEvent(ctx context.Context, scope interfaces.MemoryScope, messageID string, docs []types.MemoryDocAffinity) error {
	if messageID == "" || len(docs) == 0 {
		return nil
	}
	tx := r.db.WithContext(ctx).Begin()
	if tx.Error != nil {
		return tx.Error
	}
	tr := &masteryRepository{db: tx}
	seen := make(map[string]struct{}, len(docs))
	for _, doc := range docs {
		if doc.KnowledgeID == "" {
			continue
		}
		if _, ok := seen[doc.KnowledgeID]; ok {
			continue
		}
		seen[doc.KnowledgeID] = struct{}{}
		event := &types.MemoryCitationEvent{ID: uuid.New().String(), TenantID: scope.TenantID, SubjectID: scope.SubjectID, MessageID: messageID, KnowledgeID: doc.KnowledgeID, KnowledgeBaseID: doc.KnowledgeBaseID}
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "subject_id"}, {Name: "message_id"}, {Name: "knowledge_id"}}, DoNothing: true}).Create(event)
		if result.Error != nil {
			tx.Rollback()
			return result.Error
		}
		if result.RowsAffected == 0 {
			continue
		}
		if err := tr.BumpCitation(ctx, scope, []types.MemoryDocAffinity{doc}); err != nil {
			tx.Rollback()
			return err
		}
	}
	return tx.Commit().Error
}

// BumpCitation records cited docs in the guidance ledger, in two statements no
// matter how many documents the answer cited.
//
// It used to be an insert-then-increment pair per document plus a two-statement
// daily bump — four round trips per citation, on the path every RAG answer takes.
// The shape is now the one BumpSpreadViews established: deduplicate in Go, then a
// single multi-row upsert, because PostgreSQL rejects a statement that touches one
// conflict key twice.
//
// The deduplication also has to keep the old per-row rule, which is why the last
// mention of a document wins for knowledge_base_id but an unknown knowledge base
// never erases a known one: the single-row form updated that column only when it
// was non-empty.
func (r *masteryRepository) BumpCitation(
	ctx context.Context, scope interfaces.MemoryScope, docs []types.MemoryDocAffinity,
) error {
	if len(docs) == 0 {
		return nil
	}
	now := time.Now()

	type citedDoc struct {
		knowledgeID string
		kbID        string
	}
	order := make([]string, 0, len(docs))
	byID := make(map[string]*citedDoc, len(docs))
	for _, doc := range docs {
		if doc.KnowledgeID == "" {
			continue
		}
		existing, ok := byID[doc.KnowledgeID]
		if !ok {
			byID[doc.KnowledgeID] = &citedDoc{knowledgeID: doc.KnowledgeID, kbID: doc.KnowledgeBaseID}
			order = append(order, doc.KnowledgeID)
			continue
		}
		if doc.KnowledgeBaseID != "" {
			existing.kbID = doc.KnowledgeBaseID
		}
	}
	if len(order) == 0 {
		return nil
	}

	rows := make([]*types.MemoryCitation, 0, len(order))
	daily := make([]dailyEntry, 0, len(order))
	for _, id := range order {
		cited := byID[id]
		rows = append(rows, &types.MemoryCitation{
			ID:              uuid.New().String(),
			TenantID:        scope.TenantID,
			SubjectID:       scope.SubjectID,
			KnowledgeID:     cited.knowledgeID,
			KnowledgeBaseID: cited.kbID,
			// The increment rides on the proposed row so a fresh insert and an
			// upserted increment land on the same value.
			CiteCount:   1,
			LastCitedAt: now,
		})
		// 日聚合：citation 事件按文档 knowledge_id 记账。
		daily = append(daily, dailyEntry{
			kbID:      cited.kbID,
			subject:   cited.knowledgeID,
			eventType: types.MasteryEventCitation,
			count:     1,
		})
	}

	if err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "tenant_id"}, {Name: "subject_id"}, {Name: "knowledge_id"},
			},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"cite_count":    gorm.Expr("memory_citations.cite_count + excluded.cite_count"),
				"last_cited_at": gorm.Expr("excluded.last_cited_at"),
				"knowledge_base_id": gorm.Expr(
					"CASE WHEN excluded.knowledge_base_id <> '' THEN excluded.knowledge_base_id " +
						"ELSE memory_citations.knowledge_base_id END"),
				"updated_at": now,
			}),
		}).
		CreateInBatches(rows, masteryWriteBatchSize).Error; err != nil {
		return err
	}
	return r.bumpDailyBatch(ctx, scope, daily)
}

// BumpPageView records one effective page view with its duration.
//
// The window verdict is evaluated by the database inside a single upsert, not by
// a preceding SELECT. The old shape (count → decide → increment) had a TOCTOU
// window: two concurrent views of a page whose window had just expired could both
// conclude "not repeated" and each add a count, so the folded row could gain two
// repetitions from one moment. Folding it into one statement also drops two
// round trips per view.

func (r *masteryRepository) RecordAnswerLike(
	ctx context.Context, scope interfaces.MemoryScope, like *types.MemoryAnswerLike,
) error {
	like.ID = uuid.New().String()
	like.TenantID = scope.TenantID
	like.SubjectID = scope.SubjectID
	like.LikedAt = time.Now()
	like.CancelledAt = nil
	if err := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "tenant_id"}, {Name: "subject_id"}, {Name: "message_id"},
			},
			DoUpdates: clause.AssignmentColumns([]string{"allocations", "liked_at", "cancelled_at"}),
		}).
		Create(like).Error; err != nil {
		return err
	}
	// 日聚合：like 事件按来源文档 knowledge_id 记账，补齐时间切分回放的
	// 点赞维度。knowledge_id 全局唯一，KB 空也不与其它 KB 冲突；若分配携带
	// KB 则一并记录。
	for _, alloc := range like.Allocations {
		if err := r.bumpDaily(ctx, scope, alloc.KnowledgeBaseID, alloc.KnowledgeID, types.MasteryEventLike, 1, 0); err != nil {
			return err
		}
	}
	return nil
}

// CancelAnswerLike marks a like cancelled, so its allocations stop counting.
func (r *masteryRepository) CancelAnswerLike(
	ctx context.Context, scope interfaces.MemoryScope, messageID string,
) error {
	now := time.Now()
	return r.scoped(ctx, scope).
		Model(&types.MemoryAnswerLike{}).
		Where("message_id = ? AND cancelled_at IS NULL", messageID).
		Updates(map[string]interface{}{"cancelled_at": now}).Error
}

// RecordExposure writes one guidance exposure row.

func (r *masteryRepository) ListCitations(
	ctx context.Context, scope interfaces.MemoryScope, kbID string,
) ([]*types.MemoryCitation, error) {
	var rows []*types.MemoryCitation
	err := r.scoped(ctx, scope).
		Where("knowledge_base_id = ?", kbID).
		Find(&rows).Error
	return rows, err
}

func (r *masteryRepository) LoadNodeLedger(
	ctx context.Context, scope interfaces.MemoryScope, kbID, slug string,
	sourceKnowledgeIDs []string, cutoff time.Time,
) (*types.NodeLedger, error) {
	out := &types.NodeLedger{}
	if kbID == "" || slug == "" {
		return out, nil
	}

	// Source ids come from the wiki page; duplicates would only widen the IN list.
	ids := make([]string, 0, len(sourceKnowledgeIDs))
	seen := make(map[string]struct{}, len(sourceKnowledgeIDs))
	for _, id := range sourceKnowledgeIDs {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) > 0 {
		if err := r.scoped(ctx, scope).
			Where("knowledge_base_id = ?", kbID).
			Where("knowledge_id IN ?", ids).
			Find(&out.Citations).Error; err != nil {
			return nil, err
		}
	}
	if err := r.scoped(ctx, scope).
		Where("cancelled_at IS NULL").
		Find(&out.Likes).Error; err != nil {
		return nil, err
	}

	var view types.MemoryPageView
	switch err := r.scoped(ctx, scope).
		Where("knowledge_base_id = ? AND slug = ?", kbID, slug).
		Take(&view).Error; {
	case err == nil:
		out.View = &view
	case errors.Is(err, gorm.ErrRecordNotFound):
		// Never viewed: Evidence leaves the view fields at zero, exactly as the
		// KB-wide read does when the page has no row.
	default:
		return nil, err
	}

	recentViews, coldViews, err := r.listDailyBuckets(ctx, scope, kbID, viewDailyLedger, cutoff, slug)
	if err != nil {
		return nil, err
	}
	recentSpread, coldSpread, err := r.listDailyBuckets(ctx, scope, kbID, spreadDailyLedger, cutoff, slug)
	if err != nil {
		return nil, err
	}
	// Cold rows keep their empty EventDate and are stamped with the cutoff day by
	// the caller, so merging the two reads loses nothing.
	out.ViewBuckets = append(recentViews, coldViews...)
	out.SpreadBuckets = append(recentSpread, coldSpread...)
	return out, nil
}

func (r *masteryRepository) ListActiveLikes(
	ctx context.Context, scope interfaces.MemoryScope,
) ([]*types.MemoryAnswerLike, error) {
	var rows []*types.MemoryAnswerLike
	err := r.scoped(ctx, scope).
		Where("cancelled_at IS NULL").
		Find(&rows).Error
	return rows, err
}

// DeleteAll drops every guidance ledger row in the scope. It deliberately does
// not touch memory_doc_affinity or any long-term memory table.
//
// All six deletes run in one transaction. This is a privacy guarantee, not a
// convenience: as separate statements a failure part-way through left some ledgers
// cleared and others untouched, and the user — who sees only an error — cannot tell
// which half survived. The transaction makes the outcome all-or-nothing, which is
// what "your profile is deleted" has to mean.

func (r *masteryRepository) BumpSpreadViews(
	ctx context.Context, scope interfaces.MemoryScope, kbID, sourceSlug string, neighbors []string, seconds int64,
) error {
	if kbID == "" || sourceSlug == "" || seconds <= 0 || len(neighbors) == 0 {
		return nil
	}
	now := time.Now()
	date := now.Format("2006-01-02")
	rows := make([]*types.MemorySpreadView, 0, len(neighbors))
	seen := make(map[string]struct{}, len(neighbors))
	for _, slug := range neighbors {
		if slug == "" || slug == sourceSlug {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		rows = append(rows, &types.MemorySpreadView{
			ID:              uuid.New().String(),
			TenantID:        scope.TenantID,
			SubjectID:       scope.SubjectID,
			KnowledgeBaseID: kbID,
			Slug:            slug,
			EventDate:       date,
			SpreadSeconds:   seconds,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	// spread_seconds is qualified by table and by EXCLUDED for a reason: inside
	// ON CONFLICT DO UPDATE, a bare column name is ambiguous between the target
	// row and the proposed one, and PostgreSQL refuses it outright.
	return r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{
				{Name: "tenant_id"}, {Name: "subject_id"}, {Name: "knowledge_base_id"},
				{Name: "slug"}, {Name: "event_date"},
			},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"spread_seconds": gorm.Expr("memory_spread_views.spread_seconds + excluded.spread_seconds"),
				"updated_at":     now,
			}),
		}).
		CreateInBatches(rows, spreadWriteBatchSize).Error
}

// ListDailySpread returns the neighbour-spread buckets of one KB, split at cutoff
// under the same rule as ListDailyViews.

func (r *masteryRepository) ListDailySpread(
	ctx context.Context, scope interfaces.MemoryScope, kbID string, cutoff time.Time,
) (recent, cold []types.MasteryDailyBucket, err error) {
	return r.listDailyBuckets(ctx, scope, kbID, spreadDailyLedger, cutoff, "")
}

// LoadNodeLedger returns the ledger rows that can possibly affect one page's water
// level, and nothing else.
//
// Every read below is a point lookup inside the same (tenant, subject) scope the
// KB-wide reads use, with row counts bounded by one page instead of by the
// knowledge base: this slug's daily buckets, this slug's view row, and the
// citations of the documents this page is built from.
//
// The subject's like rows are the one exception, and they are still read whole: the
// like snapshot is keyed by message and its document scope lives inside the
// allocations JSON, so there is no column to narrow on. Filtering those is a schema
// question rather than a query one — and narrowing the other four is what removes
// the read that actually scales, since daily buckets grow with pages × days, not
// with the number of answers the subject liked.
