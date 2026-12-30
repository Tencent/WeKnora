package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"

	"github.com/stretchr/testify/require"
)

// fakeUsageRepo captures what the service writes and serves canned reads.
type fakeUsageRepo struct {
	bumped     []*types.KnowledgeUsageDaily
	rows       []*types.KnowledgeUsageDaily
	zero       []*types.KnowledgeUsageStat
	zeroN      int
	docN       int
	earliest   string
	overview   []*types.KnowledgeUsageKBOverview
	workspaces []*types.KnowledgeUsageWorkspaceOption
	err        error
}

func (f *fakeUsageRepo) BumpKnowledgeUsage(_ context.Context, row *types.KnowledgeUsageDaily) error {
	f.bumped = append(f.bumped, row)
	return f.err
}

func (f *fakeUsageRepo) ListKnowledgeUsage(
	_ context.Context, _ uint64, _ string, _, _ string,
) ([]*types.KnowledgeUsageDaily, error) {
	return f.rows, f.err
}

func (f *fakeUsageRepo) ListZeroUsageKnowledge(
	_ context.Context, _ uint64, _ string, _, _ string, _ int,
) ([]*types.KnowledgeUsageStat, int, error) {
	return f.zero, f.zeroN, f.err
}

func (f *fakeUsageRepo) CountLiveKnowledge(_ context.Context, _ uint64, _ string) (int, error) {
	return f.docN, f.err
}

func (f *fakeUsageRepo) EarliestUsageDate(_ context.Context, _ uint64, _ string) (string, error) {
	return f.earliest, f.err
}

func (f *fakeUsageRepo) ListKnowledgeUsageOverview(
	_ context.Context, _, _ string,
) ([]*types.KnowledgeUsageKBOverview, []*types.KnowledgeUsageWorkspaceOption, error) {
	return f.overview, f.workspaces, f.err
}

func newTestUsageService(repo *fakeUsageRepo, at time.Time) *KnowledgeUsageService {
	return &KnowledgeUsageService{repo: repo, now: func() time.Time { return at }}
}

// searchResult builds one retrieved chunk. The chunk id varies with the score
// so a multichunk result set has distinct chunks, which is what the hit
// counter has to count.
func searchResult(kid, kbid, title string, score float64) *types.SearchResult {
	return &types.SearchResult{
		ID:              fmt.Sprintf("chunk-%s-%0.2f", kid, score),
		KnowledgeID:     kid,
		KnowledgeBaseID: kbid,
		KnowledgeTitle:  title,
		Score:           score,
	}
}

// Three chunks of one document must count as ONE retrieval, three chunk hits.
func TestRecordRetrievalDedupesPerDocument(t *testing.T) {
	repo := &fakeUsageRepo{}
	at := time.Date(2026, 12, 4, 10, 30, 0, 0, time.UTC)
	svc := newTestUsageService(repo, at)

	svc.RecordRetrieval(context.Background(), 7, []*types.SearchResult{
		searchResult("doc-1", "kb-1", "Doc One", 0.9),
		searchResult("doc-1", "kb-1", "Doc One", 0.8),
		searchResult("doc-1", "kb-1", "Doc One", 0.7),
		searchResult("doc-2", "kb-1", "Doc Two", 0.6),
	})

	require.Len(t, repo.bumped, 2, "one row per document, not per chunk")
	byID := map[string]*types.KnowledgeUsageDaily{}
	for _, row := range repo.bumped {
		byID[row.KnowledgeID] = row
	}

	one := byID["doc-1"]
	require.Equal(t, 1, one.RetrieveRequests)
	require.Equal(t, 3, one.RetrieveChunkHits)
	require.InDelta(t, 2.4, one.ScoreSum, 1e-9)
	require.Equal(t, 3, one.ScoreCount)
	require.Equal(t, "2026-12-04", one.StatDate)
	require.Equal(t, uint64(7), one.TenantID)

	two := byID["doc-2"]
	require.Equal(t, 1, two.RetrieveRequests)
	require.Equal(t, 1, two.RetrieveChunkHits)
}

// A result without a knowledge id cannot be attributed; it must be dropped
// rather than inventing an empty-key bucket.
func TestRecordRetrievalSkipsUnattributableResults(t *testing.T) {
	repo := &fakeUsageRepo{}
	svc := newTestUsageService(repo, time.Now())

	svc.RecordRetrieval(context.Background(), 1, []*types.SearchResult{
		{ID: "chunk-x", KnowledgeID: ""},
		nil,
		searchResult("doc-1", "kb-1", "Doc One", 1),
	})

	require.Len(t, repo.bumped, 1)
	require.Equal(t, "doc-1", repo.bumped[0].KnowledgeID)
}

// Citations increment CitedAnswers once and CitedChunks per cited chunk.
func TestRecordCitationsCountsAnswersAndChunks(t *testing.T) {
	repo := &fakeUsageRepo{}
	svc := newTestUsageService(repo, time.Now())

	svc.RecordCitations(context.Background(), 3, []*types.SearchResult{
		searchResult("doc-1", "kb-1", "Doc One", 0.5),
		searchResult("doc-1", "kb-1", "Doc One", 0.4),
		searchResult("doc-2", "kb-1", "Doc Two", 0.3),
	})

	require.Len(t, repo.bumped, 2)
	byID := map[string]*types.KnowledgeUsageDaily{}
	for _, row := range repo.bumped {
		byID[row.KnowledgeID] = row
	}
	require.Equal(t, 1, byID["doc-1"].CitedAnswers)
	require.Equal(t, 2, byID["doc-1"].CitedChunks)
	require.Equal(t, 0, byID["doc-1"].RetrieveRequests, "a citation is not a retrieval")
	require.Equal(t, 1, byID["doc-2"].CitedAnswers)
	require.Equal(t, 1, byID["doc-2"].CitedChunks)
}

// A repo failure must not propagate: the caller has already answered.
func TestRecordRetrievalSwallowsErrors(t *testing.T) {
	repo := &fakeUsageRepo{err: context.DeadlineExceeded}
	svc := newTestUsageService(repo, time.Now())

	require.NotPanics(t, func() {
		svc.RecordRetrieval(context.Background(), 1, []*types.SearchResult{
			searchResult("doc-1", "kb-1", "Doc", 1),
		})
	})
}

// The stats response folds days into documents and keeps a weighted average.
func TestStatsAggregatesAcrossDays(t *testing.T) {
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	second := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	repo := &fakeUsageRepo{
		rows: []*types.KnowledgeUsageDaily{
			{
				KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", KnowledgeTitle: "Doc One",
				StatDate: "2026-12-01", RetrieveRequests: 2, RetrieveChunkHits: 5,
				CitedAnswers: 1, CitedChunks: 2, ScoreSum: 1.0, ScoreCount: 2,
				FirstUsedAt: &first, LastUsedAt: &first,
			},
			{
				KnowledgeID: "doc-1", KnowledgeBaseID: "kb-1", KnowledgeTitle: "Doc One",
				StatDate: "2026-12-02", RetrieveRequests: 3, RetrieveChunkHits: 4,
				CitedAnswers: 2, CitedChunks: 2, ScoreSum: 2.0, ScoreCount: 2,
				FirstUsedAt: &second, LastUsedAt: &second,
			},
		},
		// Nine live documents, eight of them never used: one is active.
		docN: 9, zeroN: 8,
	}
	svc := newTestUsageService(repo, time.Now())

	resp, err := svc.Stats(context.Background(), types.KnowledgeUsageQuery{
		TenantID: 1, KnowledgeBaseID: "kb-1",
		From: first, To: second,
	})
	require.NoError(t, err)
	require.Len(t, resp.Top, 1)

	top := resp.Top[0]
	require.Equal(t, 5, top.RetrieveRequests)
	require.Equal(t, 9, top.RetrieveChunkHits)
	require.Equal(t, 3, top.CitedAnswers)
	require.Equal(t, 4, top.CitedChunks)
	require.InDelta(t, 0.75, top.AvgScore, 1e-9, "(1.0+2.0)/(2+2)")
	require.Equal(t, first, *top.FirstUsedAt)
	require.Equal(t, second, *top.LastUsedAt)
	require.Equal(t, "2026-12-01", resp.From)

	// The trend carries one point per day, ordered.
	require.Len(t, resp.Trend, 2)
	require.Equal(t, "2026-12-01", resp.Trend[0].Date)
	require.Equal(t, 2, resp.Trend[0].RetrieveRequests)
	require.Equal(t, "2026-12-02", resp.Trend[1].Date)
	require.Equal(t, 3, resp.Trend[1].RetrieveRequests)

	require.Equal(t, 9, resp.DocumentTotal)
	require.Equal(t, 1, resp.ActiveDocumentTotal, "active = total - zero, so the two add up")
	require.Equal(t, 8, resp.ZeroUsageTotal)
}

// Ordering is retrievals, then citations, then id so the list is stable.
func TestStatsOrdersTopByRetrievalsThenCitations(t *testing.T) {
	day := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	repo := &fakeUsageRepo{
		rows: []*types.KnowledgeUsageDaily{
			{KnowledgeID: "b", KnowledgeBaseID: "kb", StatDate: "2026-12-03", RetrieveRequests: 5, CitedAnswers: 1},
			{KnowledgeID: "a", KnowledgeBaseID: "kb", StatDate: "2026-12-03", RetrieveRequests: 5, CitedAnswers: 3},
			{KnowledgeID: "c", KnowledgeBaseID: "kb", StatDate: "2026-12-03", RetrieveRequests: 9, CitedAnswers: 0},
		},
	}
	svc := newTestUsageService(repo, time.Now())
	resp, err := svc.Stats(context.Background(), types.KnowledgeUsageQuery{
		TenantID: 1, KnowledgeBaseID: "kb", From: day, To: day,
	})
	require.NoError(t, err)
	require.Equal(t, "c", resp.Top[0].KnowledgeID, "most retrieved first")
	require.Equal(t, "a", resp.Top[1].KnowledgeID, "tie on retrievals, more citations wins")
	require.Equal(t, "b", resp.Top[2].KnowledgeID)
}

// An inverted range is normalised rather than returning nothing.
func TestStatsNormalisesInvertedRange(t *testing.T) {
	repo := &fakeUsageRepo{}
	svc := newTestUsageService(repo, time.Now())
	later := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	earlier := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	resp, err := svc.Stats(context.Background(), types.KnowledgeUsageQuery{
		TenantID: 1, KnowledgeBaseID: "kb", From: later, To: earlier,
	})
	require.NoError(t, err)
	require.Equal(t, "2026-12-01", resp.From)
	require.Equal(t, "2026-12-09", resp.To)
}

// TestStatsReportsTrackingCoverage pins the cold-start guard. A window that
// starts after counting began is fully tracked; one that reaches back past the
// first recorded day is not, and zero_usage in that window proves nothing.
func TestStatsReportsTrackingCoverage(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		earliest string
		wantComp bool
	}{
		{"tracking started before the window", "2026-11-15", true},
		{"tracking started on the window's first day", "2026-12-01", true},
		{"tracking started inside the window", "2026-12-04", false},
		{"nothing tracked yet", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeUsageRepo{earliest: tc.earliest}
			svc := newTestUsageService(repo, time.Now())
			resp, err := svc.Stats(context.Background(), types.KnowledgeUsageQuery{
				TenantID: 1, KnowledgeBaseID: "kb", From: from, To: to,
			})
			require.NoError(t, err)
			require.Equal(t, tc.earliest, resp.TrackingSince)
			require.Equal(t, tc.wantComp, resp.TrackingComplete)
		})
	}
}

// TestRecordCitationsAttributesToTheKBOwner is the guard on the attribution rule
// the whole feature rests on: a citation belongs to the workspace that owns the
// document, not to whoever asked the question. A guest answering from a shared
// knowledge base is consuming the owner's document, and the owner is whose
// report has to show it — crediting the caller would file the hit under a
// workspace that cannot even see that document.
//
// The resolver is also consulted once per KB, not once per document, so a KB
// with several cited documents costs one lookup.
func TestRecordCitationsAttributesToTheKBOwner(t *testing.T) {
	repo := &fakeUsageRepo{}
	svc := newTestUsageService(repo, time.Now())
	calls := map[string]int{}
	svc.WithKBTenantResolver(func(_ context.Context, kbID string) uint64 {
		calls[kbID]++
		if kbID == "shared" {
			return 42
		}
		return 0
	})

	// Caller lives in workspace 7; the cited documents belong to two KBs.
	svc.RecordCitations(context.Background(), 7, []*types.SearchResult{
		searchResult("doc-1", "shared", "Doc One", 0.5),
		searchResult("doc-2", "shared", "Doc Two", 0.4),
		searchResult("doc-3", "own", "Doc Three", 0.3),
	})

	ownerOf := func(kid string) uint64 {
		for _, row := range repo.bumped {
			if row.KnowledgeID == kid {
				return row.TenantID
			}
		}
		t.Fatalf("no row written for %s", kid)
		return 0
	}
	require.Equal(t, uint64(42), ownerOf("doc-1"), "a shared KB's citation goes to its owner")
	require.Equal(t, uint64(42), ownerOf("doc-2"))
	require.Equal(t, uint64(7), ownerOf("doc-3"),
		"an unresolvable KB falls back to the caller rather than being dropped")
	require.Equal(t, 1, calls["shared"],
		"the resolver runs once per KB, not once per document")
}

func TestUsageBucketsFollowReportingTimezone(t *testing.T) {
	t.Setenv(types.EnvUsageTimezone, "Asia/Shanghai")
	repo := &fakeUsageRepo{}
	at := time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC) // 2026-12-23 01:00 CST
	svc := newTestUsageService(repo, at)

	svc.RecordRetrieval(context.Background(), 7, []*types.SearchResult{
		searchResult("doc-1", "kb-1", "Doc One", 0.9),
	})
	require.Len(t, repo.bumped, 1)
	require.Equal(t, "2026-12-23", repo.bumped[0].StatDate)

	svc.RecordCitations(context.Background(), 7, []*types.SearchResult{
		searchResult("doc-1", "kb-1", "Doc One", 0.9),
	})
	require.Len(t, repo.bumped, 2)
	require.Equal(t, "2026-12-23", repo.bumped[1].StatDate)
}

func TestStatsReportsTimezone(t *testing.T) {
	t.Setenv(types.EnvUsageTimezone, "Asia/Shanghai")
	repo := &fakeUsageRepo{}
	svc := newTestUsageService(repo, time.Now())
	loc := types.UsageLocation()
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	to := time.Date(2026, 12, 2, 0, 0, 0, 0, loc)

	resp, err := svc.Stats(context.Background(), types.KnowledgeUsageQuery{
		TenantID: 1, KnowledgeBaseID: "kb", From: from, To: to, Location: loc,
	})
	require.NoError(t, err)
	require.Equal(t, "Asia/Shanghai", resp.Timezone)
	require.Equal(t, "2026-12-01", resp.From)
	require.Equal(t, "2026-12-02", resp.To)
}

func TestOverviewAggregatesFiltersSortsAndPaginates(t *testing.T) {
	t.Setenv(types.EnvUsageTimezone, "Asia/Shanghai")
	loc := types.UsageLocation()
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	to := time.Date(2026, 12, 2, 0, 0, 0, 0, loc)
	last := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	repo := &fakeUsageRepo{
		overview: []*types.KnowledgeUsageKBOverview{
			{
				TenantID: 1, TenantName: "Alpha", KnowledgeBaseID: "kb1", KnowledgeBaseName: "Ops",
				DocumentTotal: 10, ZeroUsageTotal: 7, RetrieveRequests: 20, RetrieveChunkHits: 30,
				CitedAnswers: 2, CitedChunks: 4, LastUsedAt: &last,
			},
			{
				TenantID: 2, TenantName: "Beta", KnowledgeBaseID: "kb2", KnowledgeBaseName: "Sales",
				DocumentTotal: 5, ZeroUsageTotal: 1, RetrieveRequests: 50,
			},
			{
				TenantID: 1, TenantName: "Alpha", KnowledgeBaseID: "kb3", KnowledgeBaseName: "Empty",
				DocumentTotal: 4, ZeroUsageTotal: 4,
			},
		},
		workspaces: []*types.KnowledgeUsageWorkspaceOption{
			{TenantID: 1, TenantName: "Alpha"}, {TenantID: 2, TenantName: "Beta"},
		},
	}
	svc := newTestUsageService(repo, time.Now())

	resp, err := svc.Overview(context.Background(), types.SystemKnowledgeUsageQuery{
		From: from, To: to, Location: loc, Page: 1, PageSize: 2,
	})
	require.NoError(t, err)
	require.Equal(t, "Asia/Shanghai", resp.Timezone)
	require.Equal(t, "2026-12-01", resp.From)
	require.Equal(t, "2026-12-02", resp.To)
	require.Equal(t, 3, resp.Total)
	require.Len(t, resp.Items, 2)
	require.Equal(t, "kb2", resp.Items[0].KnowledgeBaseID, "default sort is retrievals desc")
	require.Equal(t, "kb1", resp.Items[1].KnowledgeBaseID)
	require.Equal(t, 2, resp.Summary.WorkspaceCount)
	require.Equal(t, 3, resp.Summary.KnowledgeBaseCount)
	require.Equal(t, 19, resp.Summary.DocumentTotal)
	require.Equal(t, 7, resp.Summary.ActiveDocumentTotal)
	require.Equal(t, 12, resp.Summary.ZeroUsageTotal)
	require.Equal(t, 70, resp.Summary.RetrieveRequests)
	require.Equal(t, 2, resp.Summary.CitedAnswers)
	require.Len(t, resp.Workspaces, 2)
	require.Equal(t, 3, resp.Items[1].ActiveDocumentTotal, "active = total - zero")

	page2, err := svc.Overview(context.Background(), types.SystemKnowledgeUsageQuery{
		From: from, To: to, Location: loc, Page: 2, PageSize: 2,
	})
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	require.Equal(t, "kb3", page2.Items[0].KnowledgeBaseID)

	filtered, err := svc.Overview(context.Background(), types.SystemKnowledgeUsageQuery{
		From: from, To: to, Location: loc, TenantID: 2, Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	require.Equal(t, 1, filtered.Total)
	require.Equal(t, "kb2", filtered.Items[0].KnowledgeBaseID)
	require.Equal(t, 1, filtered.Summary.WorkspaceCount)
	require.Equal(t, 5, filtered.Summary.DocumentTotal)

	searched, err := svc.Overview(context.Background(), types.SystemKnowledgeUsageQuery{
		From: from, To: to, Location: loc, Search: "ops", Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	require.Equal(t, 1, searched.Total)
	require.Equal(t, "kb1", searched.Items[0].KnowledgeBaseID)

	sorted, err := svc.Overview(context.Background(), types.SystemKnowledgeUsageQuery{
		From: from, To: to, Location: loc, Sort: "zero_usage_total", Page: 1, PageSize: 20,
	})
	require.NoError(t, err)
	require.Equal(t, []string{"kb1", "kb3", "kb2"}, []string{
		sorted.Items[0].KnowledgeBaseID, sorted.Items[1].KnowledgeBaseID, sorted.Items[2].KnowledgeBaseID,
	})
}

func TestUsageLocationResolvesTZWhenNoOverride(t *testing.T) {
	t.Setenv(types.EnvUsageTimezone, "")
	t.Setenv("TZ", "Asia/Shanghai")
	loc := types.UsageLocation()
	require.Equal(t, "Asia/Shanghai", types.UsageLocationName(loc))
}
