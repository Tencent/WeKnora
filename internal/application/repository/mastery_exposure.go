package repository

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

func (r *masteryRepository) RecordExposure(
	ctx context.Context, scope interfaces.MemoryScope, exp *types.MemoryGuideExposure,
) error {
	return r.RecordExposureBatch(ctx, scope, []*types.MemoryGuideExposure{exp})
}

// RecordExposureBatch writes a ripple's exposures in one statement. Scope and id
// are stamped here; ShownAt is left as the caller set it, so every candidate of one
// ripple carries the same instant.
func (r *masteryRepository) RecordExposureBatch(
	ctx context.Context, scope interfaces.MemoryScope, exps []*types.MemoryGuideExposure,
) error {
	if len(exps) == 0 {
		return nil
	}
	for _, exp := range exps {
		exp.ID = uuid.New().String()
		exp.TenantID = scope.TenantID
		exp.SubjectID = scope.SubjectID
	}
	return r.db.WithContext(ctx).CreateInBatches(exps, masteryWriteBatchSize).Error
}

// ListExposedToday returns the candidate slugs already exposed today for one
// (kb, trigger) pair, in a single read.
//
// The caller filters a whole ripple against it. It replaced a per-candidate "has
// this one been shown today?" count, which turned one node click into a round trip
// per candidate — and a ripple is a dozen candidates.
//
// The window is the local calendar day, matching the daily bucket's event_date and
// the page-view fold: time.Truncate(24h) cuts at UTC boundaries instead, i.e. 08:00
// in UTC+8.
func (r *masteryRepository) ListExposedToday(
	ctx context.Context, scope interfaces.MemoryScope, kbID, triggerSlug string,
) (map[string]struct{}, error) {
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var slugs []string
	if err := r.scoped(ctx, scope).
		Model(&types.MemoryGuideExposure{}).
		Where("knowledge_base_id = ? AND trigger_slug = ? AND shown_at >= ?",
			kbID, triggerSlug, dayStart).
		Distinct().
		Pluck("candidate_slug", &slugs).Error; err != nil {
		return nil, err
	}
	out := make(map[string]struct{}, len(slugs))
	for _, s := range slugs {
		out[s] = struct{}{}
	}
	return out, nil
}

// MarkExposureClicked marks the most recent unclicked exposure for a candidate
// in a KB as clicked (the candidate the user actually followed up on).
func (r *masteryRepository) MarkExposureClicked(
	ctx context.Context, scope interfaces.MemoryScope, kbID, candidateSlug string,
) error {
	now := time.Now()
	return r.scoped(ctx, scope).
		Model(&types.MemoryGuideExposure{}).
		Where("knowledge_base_id = ? AND candidate_slug = ? AND clicked_at IS NULL", kbID, candidateSlug).
		Order("shown_at DESC").
		Limit(1).
		Updates(map[string]interface{}{"clicked_at": now}).Error
}

// MarkExposureQualified marks the most recent unqualified exposure for a
// candidate in a KB as qualified: the candidate page reached the effective-view
// threshold, which is the reward signal for offline evaluation and strategy
// learning. Idempotent — only exposures without a qualified_view_at are touched.
func (r *masteryRepository) MarkExposureQualified(
	ctx context.Context, scope interfaces.MemoryScope, kbID, slug string,
) error {
	now := time.Now()
	return r.scoped(ctx, scope).
		Model(&types.MemoryGuideExposure{}).
		Where("knowledge_base_id = ? AND candidate_slug = ? AND qualified_view_at IS NULL", kbID, slug).
		Order("shown_at DESC").
		Limit(1).
		Updates(map[string]interface{}{"qualified_view_at": now}).Error
}
