package chatpipeline

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func requiredSearchFixture() *types.ChatManage {
	return &types.ChatManage{
		PipelineRequest: types.PipelineRequest{
			SearchTargets: types.SearchTargets{{
				Type: types.SearchTargetTypeKnowledgeBase, KnowledgeBaseID: "kb-1",
			}},
			EmbeddingTopK: 5,
		},
		PipelineState: types.PipelineState{RewriteQuery: "technical specification"},
	}
}

func TestRequiredSearchRejectsEmbeddingDegradation(t *testing.T) {
	for _, root := range []error{errors.New("private-provider-detail"), nil} {
		t.Run("embedding", func(t *testing.T) {
			svc := &degradingSearchKnowledgeBaseService{
				embedErr: root, searchResult: []*types.SearchResult{{ID: "keyword-hit"}},
			}
			plugin := &PluginSearch{knowledgeBaseService: svc}
			cm := requiredSearchFixture()
			err := plugin.OnEvent(WithRequiredSearch(t.Context()), types.CHUNK_SEARCH, cm,
				func() *PluginError { t.Fatal("failed embedding must not continue"); return nil })
			require.NotNil(t, err)
			require.EqualError(t, err.Err, "required_search_embedding_unavailable")
			require.Nil(t, svc.gotParams, "do not call keyword fallback or attempt another embedding")
			require.Empty(t, cm.SearchResult)
		})
	}
}

func TestRequiredSearchKeepsExplicitKeywordMode(t *testing.T) {
	svc := &degradingSearchKnowledgeBaseService{
		embedErr:     errors.New("embedding must not be needed"),
		searchResult: []*types.SearchResult{{ID: "keyword-hit"}},
	}
	cm := requiredSearchFixture()
	cm.DisableVectorMatch = true
	plugin := &PluginSearch{knowledgeBaseService: svc}
	require.Nil(t, plugin.OnEvent(WithRequiredSearch(t.Context()), types.CHUNK_SEARCH, cm,
		func() *PluginError { return nil }))
	require.Len(t, cm.SearchResult, 1)
	require.True(t, svc.gotParams.DisableVectorMatch)
}

type unresolvedRequiredSearchService struct {
	*degradingSearchKnowledgeBaseService
}

func (*unresolvedRequiredSearchService) ResolveEmbeddingModelKeys(
	context.Context, []*types.KnowledgeBase,
) map[string]string {
	return nil
}

func TestRequiredSearchRejectsUnresolvedVectorConfiguration(t *testing.T) {
	svc := &unresolvedRequiredSearchService{&degradingSearchKnowledgeBaseService{}}
	plugin := &PluginSearch{knowledgeBaseService: svc}
	err := plugin.OnEvent(WithRequiredSearch(t.Context()), types.CHUNK_SEARCH, requiredSearchFixture(),
		func() *PluginError { t.Fatal("unresolved vector scope must not continue"); return nil })
	require.NotNil(t, err)
	require.EqualError(t, err.Err, "required_search_vector_configuration_unavailable")
	require.Nil(t, svc.gotParams)
}
