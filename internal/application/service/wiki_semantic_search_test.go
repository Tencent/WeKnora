package service

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type wikiVectorFixture struct {
	interfaces.KnowledgeBaseService
	kb     *types.KnowledgeBase
	hits   []types.WikiSearchAnchor
	err    error
	calls  int
	params types.SearchParams
}

func (f *wikiVectorFixture) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return f.kb, nil
}

func (f *wikiVectorFixture) RecallWikiAnchors(
	_ context.Context, _ string, p types.SearchParams,
) ([]types.WikiSearchAnchor, error) {
	f.calls++
	f.params = p
	return f.hits, f.err
}

func newWikiVectorFixture(t *testing.T) (*gorm.DB, interfaces.WikiPageService, *wikiVectorFixture) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.WikiPage{}))
	kb := makeWikiSearchKB("kb", 1)
	kb.EmbeddingModelID = "embedding"
	kb.IndexingStrategy.VectorEnabled = true
	kb.WikiConfig = &types.WikiConfig{SemanticSearch: true}
	vector := &wikiVectorFixture{kb: kb}
	service := NewWikiPageService(repository.NewWikiPageRepository(db), nil, vector, nil, nil, nil)
	return db, service, vector
}

func wikiFixturePage(id, title, body string) *types.WikiPage {
	return &types.WikiPage{
		ID: id, TenantID: 1, KnowledgeBaseID: "kb", Slug: "guide/" + id,
		Title: title, Content: body, PageType: types.WikiPageTypeConcept, Status: types.WikiPageStatusPublished,
		ChunkRefs: types.StringArray{"chunk-" + id}, SourceRefs: types.StringArray{"doc-" + id + "|Source"},
	}
}

var wikiFixtureLink = regexp.MustCompile(`<link>\[\[guide/([^|]+)\|`)

func rankedWikiResults(t *testing.T, svc interfaces.WikiPageService, scope tools.WikiScope,
	args map[string]any,
) ([]string, *types.ToolResult) {
	t.Helper()
	input, err := json.Marshal(args)
	require.NoError(t, err)
	result, err := tools.NewWikiSearchTool(svc, nil, []tools.WikiScope{scope}, nil).Execute(context.Background(), input)
	require.NoError(t, err)
	require.True(t, result.Success, result.Error)
	var ids []string
	for _, match := range wikiFixtureLink.FindAllStringSubmatch(result.Output, -1) {
		ids = append(ids, match[1])
	}
	return ids, result
}

func TestWikiHybridScopeAndDegradation(t *testing.T) {
	db, svc, vector := newWikiVectorFixture(t)
	base := wikiFixturePage("allowed", "Expense reimbursement", "Expense documents")
	private := wikiFixturePage("outside", "Other page", "Other")
	archived := wikiFixturePage("archived", "Archived", "obsolete")
	archived.Status = types.WikiPageStatusArchived
	foreign := wikiFixturePage("foreign", "Foreign", "Foreign")
	foreign.TenantID = 2
	deleted := wikiFixturePage("deleted", "Deleted", "Deleted")
	for _, p := range []*types.WikiPage{base, private, archived, foreign, deleted} {
		require.NoError(t, db.Create(p).Error)
	}
	require.NoError(t, db.Delete(deleted).Error)
	vector.hits = []types.WikiSearchAnchor{
		{PageID: "deleted"},
		{PageID: "archived"},
		{PageID: "foreign"},
		{PageID: "outside"},
		{ChunkID: "unknown"},
		{PageID: "allowed"},
		{PageID: "allowed"},
	}
	scope := tools.WikiScope{KnowledgeBaseID: "kb", SemanticSearch: true, KnowledgeIDs: []string{"doc-allowed"}}
	ids, _ := rankedWikiResults(t, svc, scope, map[string]any{"query": "advance"})
	require.Equal(t, []string{"allowed"}, ids)
	require.True(t, vector.params.DisableKeywordsMatch)
	require.Equal(t, "advance", vector.params.QueryText)
	require.Equal(t, 1, vector.calls)
	vector.hits = []types.WikiSearchAnchor{
		{ChunkID: "unknown"}, {PageID: "deleted"}, {PageID: "archived"}, {PageID: "foreign"},
	}
	wholeKB := tools.WikiScope{KnowledgeBaseID: "kb", SemanticSearch: true}
	ids, empty := rankedWikiResults(t, svc, wholeKB, map[string]any{"query": "advance"})
	require.Equal(t, []string{"kb"}, empty.Data["semantic_empty_kbs"])
	require.Empty(t, ids)
	for _, args := range []map[string]any{
		{"query": "Expense", "regex": false}, {"query": "Expense", "regex": true}, {"query": "Expense|Other"},
	} {
		rankedWikiResults(t, svc, scope, args)
	}
	require.Equal(t, 2, vector.calls)
	vector.err = errors.New("embedding service is offline")
	ids, result := rankedWikiResults(t, svc, scope, map[string]any{"query": "Expense"})
	require.Equal(t, []string{"allowed"}, ids)
	require.Equal(t, []string{"kb"}, result.Data["semantic_fallback_kbs"])
	scope.SemanticSearch = false
	rankedWikiResults(t, svc, scope, map[string]any{"query": "Expense"})
	require.Equal(t, 3, vector.calls)
}

type (
	wikiEvalPage  struct{ ID, Title, Text string }
	wikiEvalQuery struct {
		Query, Target, Group string
		Hits                 []string
	}
)

func readWikiEvalCases[T any](t *testing.T, name string) []T {
	t.Helper()
	file, err := os.Open("testdata/wiki-search/" + name + ".jsonl")
	require.NoError(t, err)
	defer file.Close()
	var rows []T
	scan := bufio.NewScanner(file)
	for scan.Scan() {
		var item T
		require.NoError(t, json.Unmarshal(scan.Bytes(), &item))
		rows = append(rows, item)
	}
	require.NoError(t, scan.Err())
	return rows
}

func TestWikiHybridRetrievalQuality(t *testing.T) {
	db, svc, vector := newWikiVectorFixture(t)
	for _, p := range readWikiEvalCases[wikiEvalPage](t, "pages") {
		require.NoError(t, db.Create(wikiFixturePage(p.ID, p.Title, p.Text)).Error)
	}
	type metric struct {
		n, recall1, recall3 int
		reciprocal          float64
	}
	totals := map[string]*metric{}
	queries := readWikiEvalCases[wikiEvalQuery](t, "queries")
	for _, q := range queries {
		vector.hits = nil
		for _, id := range q.Hits {
			vector.hits = append(vector.hits, types.WikiSearchAnchor{ChunkID: "chunk-" + id})
		}
		for _, hybrid := range []bool{false, true} {
			ids, _ := rankedWikiResults(t, svc, tools.WikiScope{KnowledgeBaseID: "kb", SemanticSearch: hybrid},
				map[string]any{"query": q.Query, "limit": 3})
			rank := slices.Index(ids, q.Target) + 1
			mode := "lexical"
			if hybrid {
				mode = "hybrid"
			}
			key := q.Group + "/" + mode
			if totals[key] == nil {
				totals[key] = &metric{}
			}
			m := totals[key]
			m.n++
			if rank == 1 {
				m.recall1++
			}
			if rank > 0 {
				m.recall3++
				m.reciprocal += 1 / float64(rank)
			}
			if q.Group != "paraphrase" {
				require.Equal(t, 1, rank, "%s: %s -> %s", mode, q.Query, strings.Join(ids, ", "))
			}
			t.Logf("%s %s rank=%d top3=%v", mode, q.Query, rank, ids)
		}
	}
	require.Equal(t, len(queries), vector.calls)
	for _, group := range []string{"exact", "identifier", "paraphrase"} {
		for _, mode := range []string{"lexical", "hybrid"} {
			m := totals[group+"/"+mode]
			t.Logf("%s/%s: recall@1=%d/%d recall@3=%d/%d MRR@3=%.3f",
				group, mode, m.recall1, m.n, m.recall3, m.n, m.reciprocal/float64(m.n))
		}
	}
	require.Greater(t, totals["paraphrase/hybrid"].recall3, totals["paraphrase/lexical"].recall3)
}
