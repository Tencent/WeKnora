package chatpipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func parentSlotChat() *types.ChatManage {
	return &types.ChatManage{
		PipelineRequest: types.PipelineRequest{RerankTopK: 2, ParentSlotAggregation: true, RerankModelID: "rr"},
		PipelineState: types.PipelineState{RewriteQuery: "question", SearchResult: []*types.SearchResult{
			{ID: "a1", ParentChunkID: "a", KnowledgeID: "doc-a", Content: "alpha", Score: .99},
			{ID: "a2", ParentChunkID: "a", KnowledgeID: "doc-a", Content: "beta", Score: .98},
			{ID: "b1", ParentChunkID: "b", KnowledgeID: "doc-b", Content: "gamma", Score: .8},
		}},
	}
}

func TestParentSlotsSurviveRerankAndMergeLimits(t *testing.T) {
	cm := parentSlotChat()
	plugin := &PluginRerank{modelService: &rerankOnlyModelService{
		reranker: &fixedReranker{scores: []float64{.99, .98, .8}},
	}}
	require.Nil(t, plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }))
	require.Len(t, cm.RerankResult, 3, "siblings cannot spend the early rerank limit")
	got := (&PluginMerge{}).selectInputResults(context.Background(), cm)
	require.Equal(t, []string{"a1", "b1"}, searchResultIDs(got))
	require.Equal(t, []string{"a2"}, got[0].SubChunkID)
	cm.MergeResult = got
	next := func() *PluginError { return nil }
	err := (&PluginFilterTopK{}).OnEvent(context.Background(), types.FILTER_TOP_K, cm, next)
	require.Nil(t, err)
	require.Equal(t, []string{"a1", "b1"}, searchResultIDs(cm.MergeResult))
	require.True(t, cm.Clone().ParentSlotAggregation)
}

func TestParentSlotsNoRerankAndOptOut(t *testing.T) {
	cm := parentSlotChat()
	got := (&PluginMerge{}).selectInputResults(context.Background(), cm)
	require.Equal(t, []string{"a1", "b1"}, searchResultIDs(got))
	cm.ParentSlotAggregation = false
	got = (&PluginMerge{}).selectInputResults(context.Background(), cm)
	require.Equal(t, []string{"a1", "a2"}, searchResultIDs(got))
}

func TestParentSlotsRerankFailureStillBackfillsOtherParent(t *testing.T) {
	cm := parentSlotChat()
	plugin := &PluginRerank{modelService: &rerankOnlyModelService{reranker: &errorReranker{}}}
	require.Nil(t, plugin.OnEvent(context.Background(), types.CHUNK_RERANK, cm, func() *PluginError { return nil }))
	got := (&PluginMerge{}).selectInputResults(context.Background(), cm)
	require.Equal(t, []string{"a1", "b1"}, searchResultIDs(got))
	require.Equal(t, types.RerankOutcomeModelError, cm.RerankDiagnostics.Outcome)
}

type errorReranker struct{ fixedReranker }

func (*errorReranker) Rerank(context.Context, string, []string) ([]rerank.RankResult, error) {
	return nil, errors.New("model unavailable")
}
