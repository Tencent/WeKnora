package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/reranking"
	"github.com/Tencent/WeKnora/internal/types"
)

// stubReranker returns canned scores (or an error) without any network call.
type stubReranker struct {
	scores    []float64
	err       error
	calls     int
	documents []string
}

func (s *stubReranker) Rerank(
	_ context.Context, _ string, documents []string,
) ([]rerank.RankResult, error) {
	s.calls++
	s.documents = documents
	if s.err != nil {
		return nil, s.err
	}
	out := make([]rerank.RankResult, 0, len(documents))
	for i := range documents {
		score := 0.0
		if i < len(s.scores) {
			score = s.scores[i]
		}
		out = append(out, rerank.RankResult{Index: i, RelevanceScore: score})
	}
	return out, nil
}

func (s *stubReranker) GetModelName() string { return "stub-rerank" }
func (s *stubReranker) GetModelID() string   { return "stub-rerank-id" }

func newRerankTestTool(model rerank.Reranker) *SearchKnowledgeTool {
	return &SearchKnowledgeTool{
		rerankModel: model,
		config: &config.Config{
			Conversation: &config.ConversationConfig{RerankThreshold: 0.3},
		},
	}
}

func newRerankTestResults() []*searchResultWithMeta {
	return []*searchResultWithMeta{
		{SearchResult: &types.SearchResult{ID: "c1", Content: "alpha", Score: 0.02}},
		{SearchResult: &types.SearchResult{ID: "c2", Content: "beta", Score: 0.01}},
	}
}

// A rerank API failure must degrade to the raw retrieval order rather than
// dropping the recall set or re-scoring it with a chat model.
func TestRerankResults_modelErrorKeepsRawResults(t *testing.T) {
	t.Parallel()
	model := &stubReranker{err: errors.New("upstream 500")}
	tool := newRerankTestTool(model)
	results := newRerankTestResults()

	out, err := tool.rerankResults(context.Background(), "query", results, false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != len(results) {
		t.Fatalf("expected raw results to be preserved, got %d", len(out))
	}
	for i := range out {
		if out[i] != results[i] {
			t.Fatalf("result %d was replaced: %#v", i, out[i])
		}
	}
	if model.calls != 1 {
		t.Fatalf("expected exactly one rerank call, got %d", model.calls)
	}
}

// Scores below agentRerankFallbackMinScore mean nothing is relevant; the tool
// must return empty instead of resurrecting the candidates.
func TestRerankResults_allBelowFallbackFloorReturnsEmpty(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.10, 0.04}})

	out, err := tool.rerankResults(context.Background(), "query", newRerankTestResults(), false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("expected no results, got %#v", out)
	}
}

func TestRerankResults_keepsCandidatesAboveThreshold(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.9, 0.05}})

	out, err := tool.rerankResults(context.Background(), "query", newRerankTestResults(), false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 1 || out[0].ID != "c1" {
		t.Fatalf("expected only the strong candidate, got %#v", out)
	}
}

func TestRerankResults_withoutModelIsPassthrough(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(nil)
	results := newRerankTestResults()

	out, err := tool.rerankResults(context.Background(), "query", results, false)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != len(results) {
		t.Fatalf("expected passthrough, got %d results", len(out))
	}
}

// Execute must surface rerank_rejected through Data and the empty statement
// when the model scores every retrieved candidate below the fallback floor.
func TestExecuteReportsRerankRejection(t *testing.T) {
	t.Parallel()
	model := &stubReranker{scores: []float64{0.10, 0.04}}
	svc := &stubKnowledgeBaseService{
		results: []*types.SearchResult{
			{
				ID: "c1", Content: "comments section", KnowledgeID: "d1", KnowledgeBaseID: "kb-1",
				KnowledgeTitle: "Show HN: Echo", Score: 0.8,
			},
			{
				ID: "c2", Content: "unrelated notes", KnowledgeID: "d2", KnowledgeBaseID: "kb-1",
				KnowledgeTitle: "Other", Score: 0.7,
			},
		},
	}
	tool := NewSearchKnowledgeTool(
		svc, nil, nil,
		types.SearchTargets{{
			Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1,
		}},
		model,
		&config.Config{Conversation: &config.ConversationConfig{RerankThreshold: 0.3}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(
		`{"query":"Why does Echo use open-weight models to cut cost?"}`,
	))
	if err != nil || res == nil || !res.Success {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	if got, _ := res.Data["rerank_rejected"].(int); got != 2 {
		t.Fatalf("rerank_rejected = %v, want 2; data=%+v", res.Data["rerank_rejected"], res.Data)
	}
	if !strings.Contains(res.Output, "found 2 candidate chunks") ||
		!strings.Contains(res.Output, "Repeating the same query") ||
		!strings.Contains(res.Output, "mode=keyword") {
		t.Fatalf("empty statement = %q", res.Output)
	}
	if strings.Contains(res.Output, "switching mode will not help") {
		t.Fatalf("statement must not forbid a keyword retry: %q", res.Output)
	}
}

func TestRerankThreshold_default(t *testing.T) {
	t.Parallel()
	tool := &SearchKnowledgeTool{}
	if got := tool.rerankThreshold(); got != reranking.DefaultThreshold {
		t.Fatalf("default threshold = %v, want %v", got, reranking.DefaultThreshold)
	}
}

type failingSearchKBService struct {
	stubKnowledgeBaseService
	err error
}

func (s *failingSearchKBService) HybridSearch(
	context.Context, string, types.SearchParams,
) ([]*types.SearchResult, error) {
	return nil, s.err
}

// A search that failed is not an empty search: the model must not read a
// vector-store outage as "the knowledge base has no answer".
func TestExecuteReportsSearchFailure(t *testing.T) {
	t.Parallel()
	tool := NewSearchKnowledgeTool(
		&failingSearchKBService{err: errors.New("vector store unavailable")}, nil, nil,
		types.SearchTargets{{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1}},
		nil, &config.Config{Conversation: &config.ConversationConfig{}},
	)
	res, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"refund policy"}`))
	if err != nil || res == nil {
		t.Fatalf("Execute: res=%+v err=%v", res, err)
	}
	if res.Success || !strings.Contains(res.Error, "vector store unavailable") ||
		!strings.Contains(res.Error, "not evidence") {
		t.Fatalf("failure not reported: %+v", res)
	}
}

// In keyword mode the rerank model orders exact-term hits but does not reject
// them: identifiers score low with rerank models.
func TestRerankResults_keywordModeOrdersWithoutFiltering(t *testing.T) {
	t.Parallel()
	tool := newRerankTestTool(&stubReranker{scores: []float64{0.01, 0.05}})

	out, err := tool.rerankResults(context.Background(), "ERR_4012", newRerankTestResults(), true)
	if err != nil {
		t.Fatalf("rerankResults returned error: %v", err)
	}
	if len(out) != 2 || out[0].ID != "c2" {
		t.Fatalf("expected both hits ordered by model score, got %#v", out)
	}
}

func TestEmptySearchStatementDoesNotSendKeywordModeBackToKeyword(t *testing.T) {
	t.Parallel()
	msg := emptySearchStatement("ERR_4012", map[string]interface{}{"mode": SearchModeKeyword}, 1)
	if strings.Contains(msg, "retry with mode=keyword") {
		t.Fatalf("keyword-mode statement suggests keyword mode: %q", msg)
	}
}

func TestSearchKnowledgeReportsSharedRerankDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name       string
		candidates int
		model      *stubReranker
		outcome    types.RerankOutcome
		applied    bool
		wantCount  int
	}{
		{"empty", 0, &stubReranker{}, types.RerankOutcomeNoCandidates, false, 0},
		{"below threshold", 2, &stubReranker{}, types.RerankOutcomeAllBelowThreshold, true, 0},
		{"ranked", 2, &stubReranker{scores: []float64{0.1, 0.9}}, types.RerankOutcomeOK, true, 1},
		{
			"provider error", reranking.DefaultMaxCandidates + 1, &stubReranker{err: errors.New("timeout")},
			types.RerankOutcomeModelError, false, 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubKnowledgeBaseService{}
			for i := 0; i < tc.candidates; i++ {
				id := fmt.Sprintf("chunk-%03d", i)
				svc.results = append(svc.results, &types.SearchResult{
					ID: id, Content: id, Score: 1 / float64(i+1), KnowledgeBaseID: "kb-1",
				})
			}
			var calls []types.RerankDiagnostics
			tool := NewSearchKnowledgeTool(svc, nil, nil, types.SearchTargets{{
				Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1", TenantID: 1,
			}}, tc.model, nil).WithRerankDiagnostics(func(d types.RerankDiagnostics) { calls = append(calls, d) })
			res, err := tool.Execute(t.Context(), json.RawMessage(`{"query":"query","limit":1}`))
			if err != nil || !res.Success || res.Data["count"] != tc.wantCount {
				t.Fatalf("Execute = %+v, %v", res, err)
			}
			if len(calls) != 1 {
				t.Fatalf("got %d diagnostics, want 1", len(calls))
			}
			d := calls[0]
			wantCount := min(tc.candidates, reranking.DefaultMaxCandidates)
			if d.Outcome != tc.outcome || d.Applied != tc.applied || d.CandidateCount != wantCount {
				t.Fatalf("unexpected diagnostics: %+v", d)
			}
			if tc.model.err != nil && (!strings.Contains(res.Output, "chunk-000") || d.Error != tc.model.err.Error()) {
				t.Fatalf("expected raw top hit and provider failure: %+v, %+v", res, d)
			}
		})
	}
}
