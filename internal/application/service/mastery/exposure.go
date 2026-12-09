package mastery

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/application/service/memory"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

func (s *Service) RecordExposure(ctx context.Context, exp *types.MemoryGuideExposure) {
	if exp == nil {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if err := s.repo.RecordExposure(ctx, scope, exp); err != nil {
		logger.Warnf(ctx, "mastery: record exposure failed: %v", err)
	}
}

// coldCutoff returns the bucket cutoff: days before it are folded per slug, and a
// degenerate configuration (no decay floor) yields the epoch, i.e. "fold nothing".

func (s *Service) RecordExposures(ctx context.Context, kbID, triggerSlug string, candidates []string) {
	if kbID == "" || len(candidates) == 0 {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	shown, err := s.repo.ListExposedToday(ctx, scope, kbID, triggerSlug)
	if err != nil {
		logger.Warnf(ctx, "mastery: list today's exposures failed: %v", err)
		return
	}
	// 一次涟漪共用一个时间戳：同批展示的候选在评估里应当属于同一时刻。
	shownAt := time.Now()
	batch := make([]*types.MemoryGuideExposure, 0, len(candidates))
	// 候选自身也要去重：首次出现的位置保留了更好的位次，而批量插入不应把同一个
	// 候选写两遍。这与按天去重叠加后，与逐条写入的旧行为一致。
	seen := make(map[string]struct{}, len(candidates))
	for i, slug := range candidates {
		if slug == "" {
			continue
		}
		if _, dup := shown[slug]; dup {
			continue
		}
		if _, dup := seen[slug]; dup {
			continue
		}
		seen[slug] = struct{}{}
		batch = append(batch, &types.MemoryGuideExposure{
			KnowledgeBaseID: kbID,
			TriggerSlug:     triggerSlug,
			CandidateSlug:   slug,
			Strategy:        types.GuideStrategyPPRBoundary,
			Rank:            i + 1,
			ShownAt:         shownAt,
		})
	}
	if len(batch) == 0 {
		return
	}
	if err := s.repo.RecordExposureBatch(ctx, scope, batch); err != nil {
		logger.Warnf(ctx, "mastery: record exposures failed: %v", err)
	}
}

// MarkExposureClicked marks an exposure as clicked (the candidate the user
// actually followed up on).
func (s *Service) MarkExposureClicked(ctx context.Context, kbID, candidateSlug string) {
	if kbID == "" || candidateSlug == "" {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if err := s.repo.MarkExposureClicked(ctx, scope, kbID, candidateSlug); err != nil {
		logger.Warnf(ctx, "mastery: mark exposure clicked failed: %v", err)
	}
}

// MarkExposureQualified marks an exposure as qualified (the candidate page was
// effectively viewed). It is also invoked from RecordPageView, so a qualifying
// view of a previously shown boundary candidate closes the evaluation loop.
func (s *Service) MarkExposureQualified(ctx context.Context, kbID, slug string) {
	if kbID == "" || slug == "" {
		return
	}
	scope, err := memory.ResolveScope(ctx)
	if err != nil {
		return
	}
	if err := s.repo.MarkExposureQualified(ctx, scope, kbID, slug); err != nil {
		logger.Warnf(ctx, "mastery: mark exposure qualified failed: %v", err)
	}
}

// Boundary exposes the PPR frontier as a slug → score map for the graph
// endpoint. A non-zero score means the slug is on the knowledge boundary; the
// score itself lets the frontend rank one-hop neighbors when producing the
// "next step" recommendations.
func (s *Service) Boundary(levels map[string]int, adjacency map[string][]string) map[string]float64 {
	nodes := ComputeBoundary(levels, adjacency, FamiliarLevel, DefaultBoundaryTopK)
	result := make(map[string]float64, len(nodes))
	for _, n := range nodes {
		result[n.Slug] = n.Score
	}
	return result
}
