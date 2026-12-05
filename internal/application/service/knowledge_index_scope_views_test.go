package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOrdinaryIndexCleanupRetainsFullOwnedScope(t *testing.T) {
	storage := &evaluationScopeRepository{}
	registry := evaluationScopeRegistry{parentChildRetrieveRegistry{
		engine: retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType),
	}}
	tenant := &types.Tenant{ID: 1, RetrieverEngines: types.RetrieverEngines{
		Engines: []types.RetrieverEngineParams{
			{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.KeywordsRetrieverType},
			{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.VectorRetrieverType},
		},
	}}
	ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, tenant)
	engine, err := retriever.CreateRetrieveEngineForKB(ctx, registry, nil, tenant.ID, nil)
	require.NoError(t, err)
	for _, selected := range []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType} {
		kb := &types.KnowledgeBase{IndexingStrategy: types.IndexingStrategy{
			KeywordEnabled: selected == types.KeywordsRetrieverType,
			VectorEnabled:  selected == types.VectorRetrieverType,
		}}
		index, cleanup, err := knowledgeIndexEngines(ctx, kb, engine)
		require.NoError(t, err)
		require.Equal(t, selected == types.KeywordsRetrieverType, index.SupportRetriever(types.KeywordsRetrieverType))
		require.Equal(t, selected == types.VectorRetrieverType, index.SupportRetriever(types.VectorRetrieverType))
		require.Same(t, engine, cleanup, "cleanup must retain previously active index engines")
		require.True(t, cleanup.SupportRetriever(types.KeywordsRetrieverType))
		require.True(t, cleanup.SupportRetriever(types.VectorRetrieverType))
	}
}
