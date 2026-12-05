package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestOrdinaryDocumentKeywordIndexScope(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bound   bool
		missing bool
		vector  bool
	}{
		{name: "environment"},
		{name: "bound-store", bound: true},
		{name: "missing-keyword-capability", bound: true, missing: true},
		{name: "vector-only-control", vector: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &evaluationScopeEmbedder{}
			storage := &evaluationScopeRepository{vectorOnly: tc.missing}
			engine := retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType)
			registry := evaluationScopeRegistry{parentChildRetrieveRegistry{engine: engine}}
			tenant := &types.Tenant{ID: 1}
			tenant.RetrieverEngines = types.RetrieverEngines{Engines: []types.RetrieverEngineParams{
				{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.KeywordsRetrieverType},
				{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.VectorRetrieverType},
			}}
			ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, tenant)
			knowledge := &types.Knowledge{
				ID: "doc", TenantID: 1, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusProcessing,
			}
			chunks := &evaluationScopeChunks{}
			svc := &knowledgeService{
				repo: &parentChildKnowledgeRepo{knowledge: knowledge}, chunkRepo: chunks,
				modelService: parentChildModelService{embedder: model}, retrieveEngine: registry,
				ownership: evaluationScopeOwnership{}, graphEngine: parentChildGraphRepo{},
				tenantRepo: parentChildTenantRepo{}, task: parentChildTaskEnqueuer{},
			}
			kb := &types.KnowledgeBase{
				ID: "kb", TenantID: 1, EmbeddingModelID: "model",
				IndexingStrategy: types.IndexingStrategy{KeywordEnabled: !tc.vector, VectorEnabled: tc.vector},
			}
			if tc.bound {
				store := "owned-fixture-store"
				kb.VectorStoreID = &store
			}
			const text = "record R1 | ID 00123 | rate 12.50%"
			err := svc.processChunks(ctx, kb, knowledge, []types.ParsedChunk{
				{Content: text, Seq: 0, Start: 0, End: len(text), ParentIndex: -1},
				{Content: text, Seq: 1, Start: len(text), End: 2 * len(text), ParentIndex: -1},
			}, ProcessChunksOptions{})
			if tc.missing {
				require.Error(t, err)
				require.Zero(t, model.calls.Load())
				require.Zero(t, chunks.deletes, "reject before deleting retained chunks")
				require.Empty(t, chunks.created)
				require.Empty(t, storage.rows)
				return
			}
			require.NoError(t, err)
			var expectedCalls int64
			if tc.vector {
				expectedCalls = 1
			}
			require.Equal(t, expectedCalls, model.calls.Load(), "ordinary provider calls must follow the selected mode")
			require.Equal(t, tc.vector, storage.estimatedVectors)
			require.Equal(t, tc.vector, storage.savedVectors)
			require.Len(t, storage.rows, 2)
			require.NotEqual(t, storage.rows[0].SourceID, storage.rows[1].SourceID)
			for _, row := range storage.rows {
				require.Contains(t, row.Content, text)
			}
			require.ElementsMatch(t, []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType},
				engine.Support(), "shared capabilities must not be mutated")
		})
	}
}
