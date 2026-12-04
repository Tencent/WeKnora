package service

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type evaluationScopeEmbedder struct {
	parentChildEmbedder
	calls atomic.Int64
}

func (e *evaluationScopeEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	e.calls.Add(1)
	vectors := make([][]float32, len(texts))
	for i := range vectors {
		vectors[i] = []float32{1}
	}
	return vectors, nil
}

type evaluationScopeRepository struct {
	interfaces.RetrieveEngineRepository
	mu               sync.Mutex
	rows             []*types.IndexInfo
	estimatedVectors bool
	savedVectors     bool
	vectorOnly       bool
}

func (r *evaluationScopeRepository) Support() []types.RetrieverType {
	if r.vectorOnly {
		return []types.RetrieverType{types.VectorRetrieverType}
	}
	return []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType}
}

func (r *evaluationScopeRepository) DeleteByKnowledgeIDList(context.Context, []string, int, string) error {
	return nil
}

func (r *evaluationScopeRepository) EstimateStorageSize(
	_ context.Context, _ []*types.IndexInfo, params map[string]any,
) int64 {
	r.estimatedVectors = params["embedding"] != nil
	return 0
}

func (r *evaluationScopeRepository) BatchSave(
	_ context.Context, rows []*types.IndexInfo, params map[string]any,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, rows...)
	r.savedVectors = r.savedVectors || params["embedding"] != nil
	return nil
}

type evaluationScopeRegistry struct{ parentChildRetrieveRegistry }

func (r evaluationScopeRegistry) GetOrLoadByStoreID(
	context.Context, uint64, string,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

type evaluationScopeOwnership struct{}

func (evaluationScopeOwnership) StoreOwnedBy(context.Context, string, uint64) (bool, error) {
	return true, nil
}

type evaluationScopeChunks struct {
	parentChildChunkRepository
	deletes int
}

func (r *evaluationScopeChunks) DeleteChunksByKnowledgeID(context.Context, uint64, string) error {
	r.deletes++
	return nil
}

func TestEvaluationIndexScopePhysicalEmbeddingContract(t *testing.T) {
	for _, tc := range []struct {
		name    string
		mode    string
		bound   bool
		calls   int64
		missing bool
	}{
		{"bm25_env", "bm25", false, 0, false},
		{"bm25_bound_store", "bm25", true, 0, false},
		{"vector", "vector", false, 1, false},
		{"hybrid", "hybrid", false, 1, false},
		{"ordinary_unchanged", "", false, 1, false},
		{"bm25_missing_bound_capability", "bm25", true, 0, true},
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
			if tc.mode != "" {
				ctx = context.WithValue(ctx, evaluationRunKey{}, &evaluationRunBinding{
					config: interfaces.EvaluationRunConfig{Mode: tc.mode},
				})
			}
			knowledge := &types.Knowledge{
				ID: "doc", TenantID: 1, KnowledgeBaseID: "kb",
				ParseStatus: types.ParseStatusProcessing,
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
				IndexingStrategy: types.IndexingStrategy{VectorEnabled: tc.mode != "bm25", KeywordEnabled: true},
			}
			if tc.bound {
				store := "owned-fixture-store"
				kb.VectorStoreID = &store
			}
			const text = "row R1 | code 00123 | rate 12.50%"
			err := svc.processChunks(ctx, kb, knowledge, []types.ParsedChunk{
				{Content: text, Seq: 0, Start: 0, End: len(text), ParentIndex: -1},
				{Content: text, Seq: 1, Start: len(text), End: 2 * len(text), ParentIndex: -1},
			}, ProcessChunksOptions{})
			if tc.missing {
				require.Error(t, err)
				require.Zero(t, model.calls.Load())
				require.Zero(t, chunks.deletes, "reject before removing retained chunks")
				require.Empty(t, chunks.created)
				require.Empty(t, storage.rows)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.calls, model.calls.Load(), "actual KV indexer provider boundary")
			require.Len(t, storage.rows, 2, "duplicate distractors retain both distinct source records")
			require.NotEqual(t, storage.rows[0].SourceID, storage.rows[1].SourceID)
			for _, chunk := range chunks.created {
				require.Equal(t, text, chunk.Content)
			}
			require.Equal(t, tc.calls > 0, storage.estimatedVectors)
			require.Equal(t, tc.calls > 0, storage.savedVectors)
			require.ElementsMatch(t, []types.RetrieverType{types.KeywordsRetrieverType, types.VectorRetrieverType},
				engine.Support(), "shared engine capabilities must remain unchanged")
		})
	}
}
