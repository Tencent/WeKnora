package tools

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

type recordingScopeKBService struct {
	stubKnowledgeBaseService
	kbIDs  []string
	params []types.SearchParams
}

func (s *recordingScopeKBService) HybridSearch(
	_ context.Context, kbID string, params types.SearchParams,
) ([]*types.SearchResult, error) {
	s.kbIDs = append(s.kbIDs, kbID)
	s.params = append(s.params, params)
	return nil, nil
}

func (s *recordingScopeKBService) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	return []float32{1, 0}, nil
}

func (s *recordingScopeKBService) ResolveEmbeddingModelKeys(
	context.Context, []*types.KnowledgeBase,
) map[string]string {
	return map[string]string{}
}

// A tag scope that resolved to no documents stays in the targets as an empty
// document scope. The tool must neither search it as a whole KB nor run it as
// a Knowledge target without IDs (which would degrade into whole-KB search);
// if nothing searchable remains it reports an empty search instead of
// widening the scope.
func TestConcurrentSearchByTargetsSkipsEmptyDocScope(t *testing.T) {
	kbList := []*types.KnowledgeBase{
		kbWithIndexes("kb-1", true, true, ""),
		kbWithIndexes("kb-2", true, true, ""),
	}
	kbModes, _ := resolveKBSearchModes("hybrid", kbList)
	marker := &types.SearchTarget{
		Type:            types.SearchTargetTypeKnowledge,
		KnowledgeBaseID: "kb-1",
		ScopeTagIDs:     []string{"tag-a"},
	}

	service := &recordingScopeKBService{}
	tool := NewSearchKnowledgeTool(service, nil, nil, types.SearchTargets{marker}, nil, nil)

	results, failures, calls, _ := tool.concurrentSearchByTargets(
		context.Background(), "query", "hybrid", kbModes,
		types.SearchTargets{marker}, kbList, 10, 0.1, 0.1, map[string]string{},
	)

	if len(results) != 0 || len(failures) != 0 || calls != 0 {
		t.Fatalf("empty document scope must yield an empty search without calls: "+
			"results=%d failures=%v calls=%d", len(results), failures, calls)
	}
	if len(service.kbIDs) != 0 {
		t.Fatalf("empty document scope must not reach retrieval, got searches for %v", service.kbIDs)
	}

	// A mixed turn still searches the unrestricted whole-KB target.
	targets := types.SearchTargets{
		marker,
		{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-2"},
	}
	_, _, calls, _ = tool.concurrentSearchByTargets(
		context.Background(), "query", "hybrid", kbModes,
		targets, kbList, 10, 0.1, 0.1, map[string]string{},
	)
	if calls == 0 {
		t.Fatal("expected a search for the whole-KB target")
	}
	for _, id := range service.kbIDs {
		if id != "kb-2" {
			t.Fatalf("empty document scope reached retrieval for %s", id)
		}
	}
}
