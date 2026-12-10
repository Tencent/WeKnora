package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// MasteryExposureRepository is the guidance-exposure log.
type MasteryExposureRepository interface {
	// RecordExposure writes one guidance exposure row.
	RecordExposure(ctx context.Context, scope MemoryScope, exp *types.MemoryGuideExposure) error
	// RecordExposureBatch writes several exposure rows at once, so one ripple's
	// whole candidate list costs a single statement.
	RecordExposureBatch(ctx context.Context, scope MemoryScope, exps []*types.MemoryGuideExposure) error
	// ListExposedToday returns the candidate slugs already exposed today for one
	// (kb, trigger) pair, so the caller can filter a whole ripple in one read
	// instead of asking about each candidate separately.
	ListExposedToday(ctx context.Context, scope MemoryScope, kbID, triggerSlug string) (map[string]struct{}, error)
	// MarkExposureClicked marks the most recent unclicked exposure for a
	// candidate in a KB as clicked.
	MarkExposureClicked(ctx context.Context, scope MemoryScope, kbID, candidateSlug string) error
	// MarkExposureQualified marks the most recent unqualified exposure for a
	// candidate in a KB as qualified (the reward signal: the page was actually
	// viewed past the effective-view threshold).
	MarkExposureQualified(ctx context.Context, scope MemoryScope, kbID, slug string) error
}

// MasteryExposureService records exposures and computes the knowledge frontier.
type MasteryExposureService interface {
	// Boundary returns the knowledge frontier (top boundary slugs) computed via
	// personalized PageRank seeded from familiar nodes, mapped to their PPR
	// score so callers can rank candidates.
	Boundary(levels map[string]int, adjacency map[string][]string) map[string]float64
	// RecordExposure records a guidance exposure.
	RecordExposure(ctx context.Context, exp *types.MemoryGuideExposure)
	// RecordExposures records the local ripple candidates shown when the user
	// clicks a center node (deduplicated per day), feeding the PPR
	// click-through evaluation. candidates carry rank = index + 1.
	RecordExposures(ctx context.Context, kbID, triggerSlug string, candidates []string)
	// MarkExposureClicked marks an exposure as clicked (the candidate the user
	// actually followed up on).
	MarkExposureClicked(ctx context.Context, kbID, candidateSlug string)
	// MarkExposureQualified marks an exposure as qualified (the candidate page
	// was effectively viewed).
	MarkExposureQualified(ctx context.Context, kbID, slug string)
}
