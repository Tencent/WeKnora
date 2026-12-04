package retriever

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCompositeScopeKeepsOriginalRoutingAndRejectsMissingCapability(t *testing.T) {
	original := &CompositeRetrieveEngine{engineInfos: []*engineInfo{{
		retrieveEngine: &fakeEngine{},
		retrieverType:  []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType},
	}}}
	keyword, err := original.WithRetrieverTypes(types.KeywordsRetrieverType)
	require.NoError(t, err)
	require.True(t, keyword.SupportRetriever(types.KeywordsRetrieverType))
	require.False(t, keyword.SupportRetriever(types.VectorRetrieverType))
	require.True(t, original.SupportRetriever(types.VectorRetrieverType))
	_, err = keyword.WithRetrieverTypes(types.VectorRetrieverType)
	require.Error(t, err)
	_, err = original.WithRetrieverTypes()
	require.Error(t, err)
	var missing *CompositeRetrieveEngine
	_, err = missing.WithRetrieverTypes(types.KeywordsRetrieverType)
	require.Error(t, err)
	vector, err := original.WithRetrieverTypes(types.VectorRetrieverType)
	require.NoError(t, err)
	require.True(t, vector.SupportRetriever(types.VectorRetrieverType))
	require.False(t, vector.SupportRetriever(types.KeywordsRetrieverType))
	require.True(t, original.SupportRetriever(types.KeywordsRetrieverType))
}
