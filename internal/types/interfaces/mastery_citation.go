package interfaces

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// MasteryCitationRepository is the citation, like and neighbour-spread evidence ledger.
type MasteryCitationRepository interface {
	// BumpCitation records that an answer cited documents, in the guidance
	// citation ledger (decoupled from memory_doc_affinity).
	BumpCitation(ctx context.Context, scope MemoryScope, docs []types.MemoryDocAffinity) error
	// BumpCitationEvent records a message-scoped citation event idempotently.
	BumpCitationEvent(ctx context.Context, scope MemoryScope, messageID string, docs []types.MemoryDocAffinity) error
	// RecordAnswerLike upserts a like bound to a message, storing its
	// allocation snapshot.
	RecordAnswerLike(ctx context.Context, scope MemoryScope, like *types.MemoryAnswerLike) error
	// CancelAnswerLike marks a like cancelled (its allocations stop counting).
	CancelAnswerLike(ctx context.Context, scope MemoryScope, messageID string) error
	// ListCitations returns all citation rows for a KB.
	ListCitations(ctx context.Context, scope MemoryScope, kbID string) ([]*types.MemoryCitation, error)
	// ListActiveLikes returns all non-cancelled like rows.
	ListActiveLikes(ctx context.Context, scope MemoryScope) ([]*types.MemoryAnswerLike, error)
	// BumpSpreadViews credits the pages adjacent to a viewed page with the reader's
	// time on it (neighbour warmth). Self is skipped and duplicates collapse.
	BumpSpreadViews(ctx context.Context, scope MemoryScope, kbID, sourceSlug string, neighbors []string, seconds int64) error
	// ListDailySpread returns the neighbour-spread buckets of one KB split at
	// cutoff, in the same shape and under the same folding rule as ListDailyViews.
	ListDailySpread(ctx context.Context, scope MemoryScope, kbID string, cutoff time.Time) (recent, cold []types.MasteryDailyBucket, err error)
	// LoadNodeLedger returns only the ledger rows needed to score one page: the
	// citations of its source documents, its own view row and its own daily
	// buckets. The graph overlay needs the whole KB; the page-view echo needs one
	// node, and reading the whole KB for it made a page view cost scale with the
	// knowledge base rather than with the page.
	LoadNodeLedger(ctx context.Context, scope MemoryScope, kbID, slug string, sourceKnowledgeIDs []string, cutoff time.Time) (*types.NodeLedger, error)
}

// MasteryCitationService turns citation and like evidence into water levels.
type MasteryCitationService interface {
	// RecordCitations records cited docs, called alongside the existing answer
	// source recording so the guidance ledger stays in sync without touching
	// memory_doc_affinity.
	RecordCitations(ctx context.Context, messageID string, refs []types.MemoryDocAffinity)
	// RecordAnswerLike records a like for an answer message, splitting the
	// sub-linearly capped gain across the cited knowledge ids (with their KB
	// ids) into an allocation snapshot.
	RecordAnswerLike(ctx context.Context, messageID string, refs []types.MemoryDocAffinity)
	// CancelAnswerLike revokes a like.
	CancelAnswerLike(ctx context.Context, messageID string)
	// NodeMastery returns the water level (0..100) per slug for a KB.
	// slugSources maps slug -> its source knowledge ids (from WikiPage.SourceRefs),
	// so citation and like evidence (recorded by knowledge id) can be projected
	// onto pages; view evidence is recorded directly by slug.
	NodeMastery(ctx context.Context, kbID string, slugSources map[string][]string) (map[string]int, error)
	// NodeStates returns the full per-node state: water level plus last-active
	// time and a server-computed recency flag.
	NodeStates(ctx context.Context, kbID string, slugSources map[string][]string) (map[string]types.MasteryNodeState, error)
	// NodeStateForSlug returns the state of a single page.
	NodeStateForSlug(ctx context.Context, kbID, slug string, sourceKnowledgeIDs []string) (types.MasteryNodeState, error)
	// Profile returns the evidence breakdown per node, so the user can inspect
	// exactly which signals formed each node's water level.
	Profile(ctx context.Context, kbID string, slugSources map[string][]string) ([]types.MasteryNodeDetail, error)
}
