package interfaces

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// KnowledgeUsageRepository persists per-document usage counters.
//
// Kept as its own interface rather than folded into KnowledgeRepository: the
// usage recorder needs four calls and nothing else, and a narrow interface is
// what lets the recorder be tested without a database.
type KnowledgeUsageRepository interface {
	// BumpKnowledgeUsage applies the deltas for one document-day atomically,
	// inserting the row when it does not exist yet.
	BumpKnowledgeUsage(ctx context.Context, row *types.KnowledgeUsageDaily) error
	// ListKnowledgeUsage returns the rows for one KB between two dates.
	ListKnowledgeUsage(
		ctx context.Context, tenantID uint64, kbID, fromDate, toDate string,
	) ([]*types.KnowledgeUsageDaily, error)
	// ListZeroUsageKnowledge returns live documents in the KB with no usage row
	// in the window, up to limit, plus the total number of such documents.
	ListZeroUsageKnowledge(
		ctx context.Context, tenantID uint64, kbID, fromDate, toDate string, limit int,
	) ([]*types.KnowledgeUsageStat, int, error)
	// CountLiveKnowledge counts the documents still present in the KB.
	CountLiveKnowledge(ctx context.Context, tenantID uint64, kbID string) (int, error)
	// EarliestUsageDate returns the oldest stat_date recorded for the KB, or an
	// empty string when the table holds no row for it yet. Reporting uses it to
	// tell a caller whether the requested window predates tracking.
	EarliestUsageDate(ctx context.Context, tenantID uint64, kbID string) (string, error)
	// ListKnowledgeUsageOverview returns one aggregate per live knowledge base
	// in the window, plus the workspace filter options. Deleted and temporary
	// knowledge bases are excluded; empty live KBs are included with zero counts.
	ListKnowledgeUsageOverview(
		ctx context.Context, fromDate, toDate string,
	) ([]*types.KnowledgeUsageKBOverview, []*types.KnowledgeUsageWorkspaceOption, error)
}

// KnowledgeUsageRecorder records that a retrieval returned some documents.
//
// Declared as a narrow interface so the knowledge-base service can depend on
// the recorder without depending on its concrete type, which would create a
// cycle: the recorder itself needs a knowledge-base lookup to resolve owners.
type KnowledgeUsageRecorder interface {
	// RecordRetrieval adds one retrieval to the counters of every document it
	// returned, deduped per document.
	RecordRetrieval(ctx context.Context, tenantID uint64, results []*types.SearchResult)
}

// KnowledgeUsageCitationRecorder is the one method the answer path needs.
// Kept separate so the session handler cannot reach retrieval or reporting
// methods it has no business calling.
type KnowledgeUsageCitationRecorder interface {
	// RecordCitations adds one answer citation to the counters of every document
	// it cited, deduped per document.
	RecordCitations(ctx context.Context, tenantID uint64, refs []*types.SearchResult)
}

// KnowledgeUsageService is the recording side plus the reporting side.
//
// Split from KnowledgeUsageRecorder because the knowledge-base service only
// needs to report what it returned; the handler that serves the report needs
// this, and nothing else should be able to call Stats.
type KnowledgeUsageService interface {
	KnowledgeUsageRecorder
	KnowledgeUsageCitationRecorder
	// Stats reports the usage of one knowledge base over a date window.
	Stats(ctx context.Context, q types.KnowledgeUsageQuery) (*types.KnowledgeUsageStatsResponse, error)
	// Overview reports all live knowledge bases for the SystemAdmin report.
	Overview(
		ctx context.Context, q types.SystemKnowledgeUsageQuery,
	) (*types.SystemKnowledgeUsageOverviewResponse, error)
}
