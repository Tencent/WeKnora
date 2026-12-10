package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// MasteryPageViewRepository is the page-view ledger: the folded per-page view
// row and the daily buckets the water level decays along.
type MasteryPageViewRepository interface {
	// BumpPageView records one effective page view with its duration.
	BumpPageView(ctx context.Context, scope MemoryScope, kbID, slug string, duration int64) error
	// ListPageViews returns all page-view rows for a KB.
	ListPageViews(ctx context.Context, scope MemoryScope, kbID string) ([]*types.MemoryPageView, error)
	// ListDailyViews returns the view buckets of one KB split at cutoff: days on
	// or after it as one row per (slug, day), older days as one summed row per
	// slug. The buckets are the time-sliced form of the view evidence, letting the
	// water level decay each day on its own clock instead of decaying a lumped
	// total by a single latest timestamp; the split keeps that read bounded.
	ListDailyViews(ctx context.Context, scope MemoryScope, kbID string, cutoff time.Time) (recent, cold []types.MasteryDailyBucket, err error)
	// DeleteAll drops every guidance ledger row in the scope.
	DeleteAll(ctx context.Context, scope MemoryScope) error
}

// MasteryPageViewService records effective page views.
type MasteryPageViewService interface {
	// RecordPageView records an effective page view. neighbors are the slugs linked
	// to and from the viewed page (one hop, deduplicated by the caller); a fraction
	// of the reading time is credited to them as neighbour warmth.
	RecordPageView(ctx context.Context, kbID, slug string, duration int64, neighbors []string)
	// DeleteAll clears the person's guidance ledgers.
	DeleteAll(ctx context.Context) error
}
