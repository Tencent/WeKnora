package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// The stored hash joins each list with commas, so it loses element boundaries.
// Content is a clone-local key. Status only breaks ties between equal entries.
type faqCloneKey struct {
	content  string
	tagID    string
	enabled  bool
	flags    types.ChunkFlags
	strategy types.AnswerStrategy
}

func faqCloneKeys(
	side string, chunks map[string]*types.Chunk, knownContent map[string]string,
) (map[string]faqCloneKey, error) {
	keys := make(map[string]faqCloneKey, len(chunks))
	for id, chunk := range chunks {
		meta, err := chunk.FAQMetadata()
		if err != nil || meta == nil || meta.StandardQuestion == "" || len(meta.Answers) == 0 {
			return nil, fmt.Errorf("invalid FAQ metadata for %s chunk %s", side, id)
		}
		content := knownContent[id]
		if content == "" {
			m := meta.Normalize()
			slices.Sort(m.SimilarQuestions)
			slices.Sort(m.NegativeQuestions)
			slices.Sort(m.Answers)
			encoded, err := json.Marshal(struct {
				Question                   string
				Similar, Negative, Answers []string
			}{m.StandardQuestion, m.SimilarQuestions, m.NegativeQuestions, m.Answers})
			if err != nil {
				return nil, fmt.Errorf("encode FAQ content for %s chunk %s: %w", side, id, err)
			}
			content = string(encoded)
		}
		keys[id] = faqCloneKey{
			content: content, tagID: chunk.TagID, enabled: chunk.IsEnabled,
			flags: chunk.Flags, strategy: types.NormalizeAnswerStrategy(meta.AnswerStrategy),
		}
	}
	return keys, nil
}

// The repository scans by KB, while preflight validates the document and its
// children. Check the entire original diff before resolving any target tags.
func validateFAQCloneDiff(diff *types.FAQChunkDiffResult, src, dst map[string]*types.Chunk) error {
	seenSrc := make(map[string]bool, len(src))
	seenDst := make(map[string]bool, len(dst))
	for _, id := range diff.ChunksToAdd {
		if src[id] == nil || seenSrc[id] {
			return fmt.Errorf("invalid FAQ source diff")
		}
		seenSrc[id] = true
	}
	for _, id := range diff.ChunksToDelete {
		if dst[id] == nil {
			return fmt.Errorf("FAQ target diff escaped transfer scope")
		}
		seenDst[id] = true
	}
	matchedEmptyHash := false
	for _, pair := range diff.MatchedPairs {
		if src[pair.SrcChunkID] == nil || dst[pair.DstChunkID] == nil || seenSrc[pair.SrcChunkID] {
			return fmt.Errorf("invalid FAQ matched diff")
		}
		seenSrc[pair.SrcChunkID] = true
		seenDst[pair.DstChunkID] = true
		if dst[pair.DstChunkID].ContentHash == "" && src[pair.SrcChunkID].ContentHash == "" {
			matchedEmptyHash = true
		}
	}
	if len(seenSrc) != len(src) {
		return fmt.Errorf("FAQ source changed during clone preflight")
	}
	// Reject disappearing targets before planning deletions. Only the additional
	// empty-hash rows of a matched group are absent from a complete diff.
	for id, chunk := range dst {
		if !seenDst[id] && (chunk.ContentHash != "" || !matchedEmptyHash) {
			return fmt.Errorf("FAQ target changed during clone preflight")
		}
	}
	return nil
}

// Reconcile across all three lists: legacy hashes can differ for equal content,
// and the hash diff can pair several sources with the same first destination or
// omit additional empty-hash destinations altogether.
func reconcileFAQCloneDiff(
	diff *types.FAQChunkDiffResult, src, dst map[string]*types.Chunk, resolveTag func(string) string,
) (*types.FAQChunkDiffResult, error) {
	if err := validateFAQCloneDiff(diff, src, dst); err != nil {
		return nil, err
	}
	sources, err := faqCloneKeys("source", src, nil)
	if err != nil {
		return nil, err
	}
	// Clone copies metadata verbatim. Reuse only the normalized content of
	// byte-identical pairs. Both sides still parse and validate each row.
	knownContent := make(map[string]string, len(diff.MatchedPairs))
	for _, pair := range diff.MatchedPairs {
		if bytes.Equal(src[pair.SrcChunkID].Metadata, dst[pair.DstChunkID].Metadata) {
			knownContent[pair.DstChunkID] = sources[pair.SrcChunkID].content
		}
	}
	targets, err := faqCloneKeys("target", dst, knownContent)
	if err != nil {
		return nil, err
	}
	result := &types.FAQChunkDiffResult{
		MatchedPairs: make([]types.FAQChunkSyncPair, 0, len(diff.MatchedPairs)),
	}
	srcIDs, dstIDs := slices.Sorted(maps.Keys(sources)), slices.Sorted(maps.Keys(targets))
	eligible := make(map[string]bool, len(targets))
	for id, key := range targets {
		if dst[id].Status == int(types.ChunkStatusIndexed) {
			eligible[key.content] = true
		}
	}

	// Reserve exact status matches first. Pair the rest by content in stable
	// ID order, consuming each target once even in large duplicate groups.
	for _, exact := range []bool{true, false} {
		if len(sources) == 0 || len(targets) == 0 {
			break
		}
		queues := make(map[faqCloneKey][]string, len(targets))
		for _, id := range dstIDs {
			key, ok := targets[id]
			if !ok || dst[id].Status != int(types.ChunkStatusIndexed) {
				continue
			}
			if !exact {
				key = faqCloneKey{content: key.content}
			}
			queues[key] = append(queues[key], id)
		}
		if len(queues) == 0 {
			break
		}
		for _, id := range srcIDs {
			key, ok := sources[id]
			if !ok || !eligible[key.content] {
				continue
			}
			if !exact {
				key = faqCloneKey{content: key.content}
			} else if key.tagID != "" {
				key.tagID = resolveTag(key.tagID)
			}
			if ids := queues[key]; len(ids) > 0 {
				result.MatchedPairs = append(result.MatchedPairs, types.FAQChunkSyncPair{
					SrcChunkID: id, DstChunkID: ids[0],
				})
				queues[key] = ids[1:]
				delete(sources, id)
				delete(targets, ids[0])
			}
		}
	}

	// Keep the original insertion batches ahead of newly discovered changes.
	for _, id := range diff.ChunksToAdd {
		if _, ok := sources[id]; ok {
			result.ChunksToAdd = append(result.ChunksToAdd, id)
			delete(sources, id)
		}
	}
	result.ChunksToAdd = append(result.ChunksToAdd, slices.Sorted(maps.Keys(sources))...)
	result.ChunksToDelete = slices.Sorted(maps.Keys(targets))
	return result, nil
}

type faqStatusSyncPlan struct {
	Pairs   []types.FAQChunkSyncPair
	SrcByID map[string]*types.FAQChunkStatus
	DstByID map[string]*types.FAQChunkStatus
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
		}
	}
	return &faqStatusSyncPlan{Pairs: pairs, SrcByID: srcByID, DstByID: dstByID}, nil
}

func (s *knowledgeService) syncFAQChunkStatusBatch(
	ctx context.Context,
	dstKB *types.KnowledgeBase,
	pairs []types.FAQChunkSyncPair,
	srcByID, dstByID map[string]*types.FAQChunkStatus,
	resolveTag func(srcTagID string) string,
) error {
	if len(pairs) == 0 {
		return nil
	}
	tenantID := types.MustTenantIDFromContext(ctx)
	enabledUpdates := make(map[string]bool)
	recommendedUpdates := make(map[string]bool)
	tagUpdates := make(map[string]string)
	rows := make([]*types.Chunk, 0, len(pairs))
	metadataIDs := make([]string, 0)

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
		rows = append(rows, &types.Chunk{
			ID: dst.ID, IsEnabled: src.IsEnabled, Flags: src.Flags,
			TagID: mappedTag, UpdatedAt: time.Now(),
		})
		if dst.IsEnabled != src.IsEnabled {
			enabledUpdates[dst.ID] = src.IsEnabled
		}
		srcRec := src.Flags.HasFlag(types.ChunkFlagRecommended)
		dstRec := dst.Flags.HasFlag(types.ChunkFlagRecommended)
		if srcRec != dstRec {
			recommendedUpdates[dst.ID] = srcRec
		}
		if mappedTag != dst.TagID {
			tagUpdates[dst.ID] = mappedTag
		}
		if types.NormalizeAnswerStrategy(src.AnswerStrategy) != types.NormalizeAnswerStrategy(dst.AnswerStrategy) {
			metadataIDs = append(metadataIDs, dst.ID)
		}
	}
	for _, row := range rows {
		// These are status-only snapshots. UpdateChunks also writes content and
		// indexing status, which are absent here and must remain unchanged.
		fields := map[string]interface{}{
			"is_enabled": row.IsEnabled, "flags": int(row.Flags), "tag_id": row.TagID,
		}
		if err := s.chunkRepo.UpdateChunkFieldsByIDs(ctx, tenantID, []string{row.ID}, fields); err != nil {
			return err
		}
	}
	for _, dstID := range metadataIDs {
		src := srcForDst(pairs, srcByID, dstID)
		dst := dstByID[dstID]
		if src == nil || dst == nil {
			continue
		}
		patched, err := types.PatchFAQAnswerStrategy(dst.Metadata, src.Metadata)
		if err != nil {
			return fmt.Errorf("patch answer_strategy for %s: %w", dstID, err)
		}
		full, err := s.chunkRepo.GetChunkByID(ctx, tenantID, dstID)
		if err != nil {
			return err
		}
		full.Metadata = patched
		full.UpdatedAt = time.Now()
		if err := s.chunkRepo.UpdateChunk(ctx, full); err != nil {
			return err
		}
	}
	if len(enabledUpdates) == 0 && len(tagUpdates) == 0 && len(recommendedUpdates) == 0 {
		return nil
	}
	engine, err := retriever.CreateRetrieveEngineForKB(
		ctx, s.retrieveEngine, s.ownership, tenantID, dstKB.VectorStoreID)
	if err != nil {
		return err
	}
	if len(enabledUpdates) > 0 {
		if err := engine.BatchUpdateChunkEnabledStatus(ctx, enabledUpdates); err != nil {
			return err
		}
	}
	if len(tagUpdates) > 0 {
		if err := engine.BatchUpdateChunkTagID(ctx, tagUpdates); err != nil {
			return err
		}
	}
	if len(recommendedUpdates) > 0 {
		// Vector-store recommended flag sync is not yet available on all backends in
		// this branch; DB flags were already updated above.
		logger.Warnf(ctx, "FAQ clone sync: skipped vector recommended update for %d chunks (DB flags updated)", len(recommendedUpdates))
	}
	return nil
}

func srcForDst(pairs []types.FAQChunkSyncPair, srcByID map[string]*types.FAQChunkStatus, dstID string) *types.FAQChunkStatus {
	for _, p := range pairs {
		if p.DstChunkID == dstID {
			return srcByID[p.SrcChunkID]
		}
	}
	return nil
}
