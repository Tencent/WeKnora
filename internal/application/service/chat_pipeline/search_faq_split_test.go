package chatpipeline

import (
	"context"
	"sort"
	"sync"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type faqSplitSearchKBService struct {
	interfaces.KnowledgeBaseService
	kbs        []*types.KnowledgeBase
	mu         sync.Mutex
	params     []types.SearchParams
	embedCalls int
}

func (s *faqSplitSearchKBService) GetKnowledgeBasesByIDsOnly(
	context.Context, []string,
) ([]*types.KnowledgeBase, error) {
	return s.kbs, nil
}

func (s *faqSplitSearchKBService) ResolveEmbeddingModelKeys(
	context.Context, []*types.KnowledgeBase,
) map[string]string {
	keys := make(map[string]string, len(s.kbs))
	for _, kb := range s.kbs {
		keys[kb.ID] = "shared|endpoint"
	}
	return keys
}

func (s *faqSplitSearchKBService) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embedCalls++
	return []float32{0.1, 0.2}, nil
}

func (s *faqSplitSearchKBService) HybridSearch(
	_ context.Context, id string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.params = append(s.params, params)
	return []*types.SearchResult{{
		ID:              "hit-" + id,
		Content:         "content-" + id,
		KnowledgeBaseID: id,
		KnowledgeID:     "knowledge-" + id,
	}}, nil
}

// The quick-answer chat pipeline searches document and FAQ knowledge bases
// separately: a single HybridSearch call over both fuses FAQ vector hits with
// document vector+keyword hits through weighted RRF, and the MatchCount cut
// drops the FAQ before rerank.
func TestSearchSplitsFAQAndDocumentKnowledgeBases(t *testing.T) {
	docIndexing := types.DefaultIndexingStrategy()
	faqIndexing := types.IndexingStrategy{VectorEnabled: true}
	svc := &faqSplitSearchKBService{kbs: []*types.KnowledgeBase{
		{
			ID: "doc-1", Type: types.KnowledgeBaseTypeDocument, EmbeddingModelID: "embedding-1",
			IndexingStrategy: docIndexing,
		},
		{
			ID: "doc-2", Type: types.KnowledgeBaseTypeDocument, EmbeddingModelID: "embedding-1",
			IndexingStrategy: docIndexing,
		},
		{
			ID: "faq-1", Type: types.KnowledgeBaseTypeFAQ, EmbeddingModelID: "embedding-1",
			IndexingStrategy: faqIndexing,
		},
	}}
	plugin := &PluginSearch{knowledgeBaseService: svc}
	chatManage := &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "doc-1"},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "doc-2"},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "faq-1"},
			},
			EmbeddingTopK: 5,
		},
		PipelineState: types.PipelineState{RewriteQuery: "某项目的数据开发是谁"},
	}
	nextCalled := false
	err := plugin.OnEvent(context.Background(), types.CHUNK_SEARCH, chatManage, func() *PluginError {
		nextCalled = true
		return nil
	})
	if err != nil {
		t.Fatalf("OnEvent: %v", err)
	}
	if !nextCalled {
		t.Fatal("next was not called")
	}
	if len(svc.params) != 2 {
		t.Fatalf("expected separate HybridSearch calls for FAQ and document bases, got %d: %+v",
			len(svc.params), svc.params)
	}
	if svc.embedCalls != 1 {
		t.Fatalf("embedding calls = %d, want 1 shared group embedding", svc.embedCalls)
	}

	var faqCall, docCall *types.SearchParams
	for i := range svc.params {
		p := &svc.params[i]
		if p.MatchCount != 5 {
			t.Fatalf("MatchCount = %d, want 5", p.MatchCount)
		}
		if len(p.QueryEmbedding) != 2 {
			t.Fatalf("query embedding not propagated: %+v", p.QueryEmbedding)
		}
		containsFAQ := false
		for _, id := range p.KnowledgeBaseIDs {
			if id == "faq-1" {
				containsFAQ = true
			}
		}
		if containsFAQ {
			faqCall = p
		} else {
			docCall = p
		}
	}
	if faqCall == nil || len(faqCall.KnowledgeBaseIDs) != 1 || faqCall.KnowledgeBaseIDs[0] != "faq-1" {
		t.Fatalf("FAQ call = %+v, want only [faq-1]", faqCall)
	}
	if docCall == nil || len(docCall.KnowledgeBaseIDs) != 2 {
		t.Fatalf("document call = %+v, want [doc-1 doc-2]", docCall)
	}
	docIDs := append([]string(nil), docCall.KnowledgeBaseIDs...)
	sort.Strings(docIDs)
	if docIDs[0] != "doc-1" || docIDs[1] != "doc-2" {
		t.Fatalf("document call KBs = %v", docIDs)
	}

	got := make([]string, 0, len(chatManage.SearchResult))
	for _, r := range chatManage.SearchResult {
		got = append(got, r.ID)
	}
	sort.Strings(got)
	want := []string{"hit-doc-1", "hit-faq-1"}
	if len(got) != len(want) {
		t.Fatalf("result ids = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("result ids = %v, want %v", got, want)
		}
	}
}

func TestSplitFullKBIDsByFAQ(t *testing.T) {
	kbMap := map[string]*types.KnowledgeBase{
		"doc":  {ID: "doc", Type: types.KnowledgeBaseTypeDocument},
		"faq":  {ID: "faq", Type: types.KnowledgeBaseTypeFAQ},
		"wiki": {ID: "wiki", Type: types.KnowledgeBaseTypeWiki},
	}
	faq, docs := splitFullKBIDsByFAQ([]string{"faq", "doc", "missing", "wiki"}, kbMap)
	if len(faq) != 1 || faq[0] != "faq" {
		t.Fatalf("faq ids = %v, want [faq]", faq)
	}
	if len(docs) != 3 || docs[0] != "doc" || docs[1] != "missing" || docs[2] != "wiki" {
		t.Fatalf("doc ids = %v, want [doc missing wiki]", docs)
	}
}
