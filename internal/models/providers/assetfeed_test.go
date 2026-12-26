package providers_test

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/providers"
	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAssetFeedProviderDefaults(t *testing.T) {
	v, ok := modelruntime.Get("assetfeed")
	require.True(t, ok)
	require.Equal(t, []types.ModelType{types.ModelTypeEmbedding, types.ModelTypeRerank}, v.ModelTypes)
	require.Equal(t, "https://api.assetfeed.com/api/v1/models", v.GetDefaultURL(types.ModelTypeEmbedding))
	require.Equal(t, v.GetDefaultURL(types.ModelTypeEmbedding), v.GetDefaultURL(types.ModelTypeRerank))
	require.Equal(t, "assetfeed", modelruntime.DetectByURL(v.GetDefaultURL(types.ModelTypeEmbedding)))
	require.Error(t, v.ValidateConfig(&providers.Config{ModelName: "assetfeed/assetfeed-embed-v1.3"}))
	require.NoError(t, v.ValidateConfig(&providers.Config{ModelName: "assetfeed/assetfeed-embed-v1.3", APIKey: "k"}))

	embedding, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "assetfeed", Model: "assetfeed/assetfeed-embed-v1.3", ModelType: types.ModelTypeEmbedding,
	})
	require.NoError(t, err)
	require.True(t, embedding.Cataloged)
	require.Equal(t, 768, embedding.Spec.Dimension)
	require.True(t, embedding.Embeddings.SendEncodingFormat)
	require.Equal(t, "dimensions", embedding.Embeddings.DimensionsField)
	require.Equal(t, "input_type", embedding.Embeddings.InputTypeField)
	require.Equal(t, "document", embedding.Embeddings.InputTypeValue(api.EmbedDocument))
	require.Equal(t, "query", embedding.Embeddings.InputTypeValue(api.EmbedQuery))
	require.Equal(t, 64, embedding.Embeddings.MaxBatchSize)

	alias, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "assetfeed", Model: "assetfeed/assetfeed-embed-v1", ModelType: types.ModelTypeEmbedding,
	})
	require.NoError(t, err)
	require.True(t, alias.Cataloged)
	require.Equal(t, 768, alias.Spec.Dimension)

	reranker, err := modelruntime.Resolve(modelruntime.Ref{
		Provider: "assetfeed", Model: "assetfeed/assetfeed-rerank-v1", ModelType: types.ModelTypeRerank,
	})
	require.NoError(t, err)
	require.True(t, reranker.Cataloged)
	require.Equal(t, api.RerankCohere, reranker.RerankAPI)
	require.Equal(t, 100, reranker.Rerank.MaxDocuments)
	require.True(t, reranker.Rerank.SendTopN)
	require.Equal(t, api.ScoreProbability, reranker.Rerank.ScoreScale)
}
