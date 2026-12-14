package chatpipeline

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// Compare the actual backend requests, including the absence of a filter,
// rather than just checking that the returned text happens to match.
func TestRetrievalScopeContract(t *testing.T) {
	for _, profiles := range []string{"", "quick"} {
		t.Run("profiles="+profiles, func(t *testing.T) {
			t.Setenv("WEKNORA_RETRIEVAL_ENGINE_PROFILES", profiles)
			svc := &imageQuerySearchKBService{
				kbs: make(map[string]*types.KnowledgeBase), keys: map[string]string{
					"a": "768", "b": "768", "c": "768", "d": "1024",
				},
			}
			for id := range svc.keys {
				svc.kbs[id] = imageSearchKB(id)
			}
			p := &PluginSearch{knowledgeBaseService: svc}
			cm := &types.ChatManage{
				PipelineRequest: types.PipelineRequest{
					SearchTargets: types.SearchTargets{
						{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "a"},
						{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "b"},
						{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "c", KnowledgeIDs: []string{"一份资料"},
							ScopeTagIDs: []string{"制度"}, DisableRecallThresholds: true},
						{Type: types.SearchTargetTypeKnowledge, KnowledgeBaseID: "d"},
						{Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "d", TagIDs: []string{"faq"}},
					},
					EmbeddingTopK: 7, VectorThreshold: .7, KeywordThreshold: .3,
				},
				PipelineState: types.PipelineState{RewriteQuery: "  住宿超标  "},
			}
			_, err := p.searchByTargets(context.Background(), cm)
			require.NoError(t, err)
			require.Equal(t, 2, svc.textCalls)
			require.Equal(t, map[string]int{"a": 1, "c": 1, "d": 1}, svc.hybridCalls)
			require.Equal(t, []string{"a", "b"}, svc.params["a"].KnowledgeBaseIDs)
			require.Equal(t, .7, svc.params["a"].VectorThreshold)
			require.Zero(t, svc.params["c"].VectorThreshold)
			require.Zero(t, svc.params["c"].KeywordThreshold)
			require.Equal(t, []string{"一份资料"}, svc.params["c"].KnowledgeIDs)
			require.Equal(t, []string{"制度"}, svc.params["c"].ScopeTagIDs)
			require.Equal(t, []string{"faq"}, svc.params["d"].TagIDs)
			for _, params := range svc.params {
				require.Equal(t, 7, params.MatchCount)
				require.True(t, params.SkipContextEnrichment)
				require.Equal(t, "住宿超标", params.QueryText)
			}
		})
	}
}
