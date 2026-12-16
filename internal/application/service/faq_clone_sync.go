package service

import (
	"context"
	"fmt"
	"maps"
	"slices"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type faqStatusSyncPlan struct {
	Pairs        []types.FAQChunkSyncPair
	UnchangedIDs []string
	SrcByID      map[string]*types.FAQChunkStatus
	DstByID      map[string]*types.FAQChunkStatus
}

func (s *knowledgeService) buildFAQStatusSyncPlan(
	ctx context.Context,
	srcTenantID, dstTenantID uint64,
	matched []types.FAQChunkSyncPair,
	resolveTag func(srcTagID string) string,
) (*faqStatusSyncPlan, error) {
	if len(matched) == 0 {
		return &faqStatusSyncPlan{}, nil
	}
	srcIDs := make([]string, 0, len(matched))
	dstIDs := make([]string, 0, len(matched))
	for _, p := range matched {
		srcIDs = append(srcIDs, p.SrcChunkID)
		dstIDs = append(dstIDs, p.DstChunkID)
	}
	srcByID, err := s.chunkRepo.ListFAQChunkStatusByIDs(ctx, srcTenantID, srcIDs)
	if err != nil {
		return nil, err
	}
	dstByID, err := s.chunkRepo.ListFAQChunkStatusByIDs(ctx, dstTenantID, dstIDs)
	if err != nil {
		return nil, err
	}
	var unchanged []string
	pairs := make([]types.FAQChunkSyncPair, 0)
	for _, p := range matched {
		src, dst := srcByID[p.SrcChunkID], dstByID[p.DstChunkID]
		if src == nil || dst == nil {
			continue
		}
		mappedTag := ""
		if src.TagID != "" {
			mappedTag = resolveTag(src.TagID)
		}
		if types.FAQChunkNeedsStatusSync(src, dst, mappedTag) {
			pairs = append(pairs, p)
		} else {
			unchanged = append(unchanged, p.DstChunkID)
		}
	}
	return &faqStatusSyncPlan{Pairs: pairs, UnchangedIDs: unchanged, SrcByID: srcByID, DstByID: dstByID}, nil
}

func (s *knowledgeService) syncFAQChunkStatusBatch(
	ctx context.Context,
	dstKB *types.KnowledgeBase,
	pairs []types.FAQChunkSyncPair,
	srcByID, dstByID map[string]*types.FAQChunkStatus,
	resolveTag func(srcTagID string) string,
) error {
	if len(pairs) == 0 {
		return s.syncPendingFAQFields(ctx, dstKB, slices.Collect(maps.Keys(dstByID)))
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	enabledUpdates := make(map[string]bool)
	recommendedUpdates := make(map[string]bool)
	tagUpdates := make(map[string]string)
	patches := make(map[string]map[string]any)

	for _, p := range pairs {
		src, dst := srcByID[p.SrcChunkID], dstByID[p.DstChunkID]
		if src == nil || dst == nil {
			continue
		}
		mappedTag := ""
		if src.TagID != "" {
			mappedTag = resolveTag(src.TagID)
		}
		if !types.FAQChunkNeedsStatusSync(src, dst, mappedTag) {
			continue
		}
		fields := make(map[string]any)
		if dst.Flags != src.Flags {
			fields["flags"] = int(src.Flags)
		}
		if dst.IsEnabled != src.IsEnabled {
			fields["is_enabled"] = src.IsEnabled
			enabledUpdates[dst.ID] = src.IsEnabled
		}
		srcRec := src.Flags.HasFlag(types.ChunkFlagRecommended)
		dstRec := dst.Flags.HasFlag(types.ChunkFlagRecommended)
		if srcRec != dstRec {
			recommendedUpdates[dst.ID] = srcRec
		}
		if mappedTag != dst.TagID {
			fields["tag_id"] = mappedTag
			tagUpdates[dst.ID] = mappedTag
		}
		if types.NormalizeAnswerStrategy(src.AnswerStrategy) != types.NormalizeAnswerStrategy(dst.AnswerStrategy) {
			patched, err := types.PatchFAQAnswerStrategy(dst.Metadata, src.Metadata)
			if err != nil {
				return fmt.Errorf("patch answer_strategy for %s: %w", dst.ID, err)
			}
			fields["metadata"] = patched
		}
		patches[dst.ID] = fields
	}
	changes := &faqFieldChanges{enabled: enabledUpdates, tags: tagUpdates}
	if err := s.commitFAQFields(ctx, dstKB, changes, func(tx interfaces.ChunkRepository) error {
		for _, id := range slices.Sorted(maps.Keys(patches)) {
			if err := tx.UpdateChunkFieldsByIDs(ctx, tenantID, []string{id}, patches[id]); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if len(recommendedUpdates) > 0 {
		// Vector-store recommended flag sync is not yet available on all backends in
		// this branch; DB flags were already updated above.
		logger.Warnf(ctx, "FAQ clone sync: skipped vector recommended update for %d chunks (DB flags updated)", len(recommendedUpdates))
	}
	return nil
}
