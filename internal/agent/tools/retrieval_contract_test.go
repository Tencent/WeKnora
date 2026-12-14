package tools

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

type degradedKB struct {
	stubKnowledgeBaseService
	mu     sync.Mutex
	calls  int
	params []types.SearchParams
}

func (*degradedKB) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{kbWithIndexes("a", true, true, ""), kbWithIndexes("b", true, true, "")}, nil
}

func (*degradedKB) ResolveEmbeddingModelKeys(context.Context, []*types.KnowledgeBase) map[string]string {
	return map[string]string{"a": "shared", "b": "shared"}
}

func (s *degradedKB) GetQueryEmbedding(context.Context, string, string) ([]float32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return nil, errors.New("unavailable")
}

func (s *degradedKB) HybridSearch(_ context.Context, _ string, p types.SearchParams) ([]*types.SearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.params = append(s.params, p)
	return []*types.SearchResult{{ID: "1", KnowledgeBaseID: "a", KnowledgeID: "doc", Content: "财务部特批", Score: .9}}, nil
}

func TestRetrievalToolContract(t *testing.T) {
	for _, profiles := range []string{"", "agent_tool"} {
		t.Run("profiles="+profiles, func(t *testing.T) {
			t.Setenv("WEKNORA_RETRIEVAL_ENGINE_PROFILES", profiles)
			kb := new(degradedKB)
			tool := NewSearchKnowledgeTool(kb, nil, nil, types.SearchTargets{
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "a", TenantID: 1},
				{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "b", TenantID: 1},
			}, nil, nil)
			result, err := tool.Execute(context.Background(), json.RawMessage(`{"query":"差旅","mode":"hybrid"}`))
			require.NoError(t, err)
			require.True(t, result.Success)
			require.Equal(t, 1, kb.calls)
			require.Len(t, kb.params, 1)
			require.Equal(t, []string{"a", "b"}, kb.params[0].KnowledgeBaseIDs)
			require.True(t, kb.params[0].DisableVectorMatch)
			require.False(t, kb.params[0].DisableKeywordsMatch)
			require.Equal(t, "keyword", result.Data["mode"])
			require.Contains(t, result.Output, "财务部特批")
		})
	}
}
