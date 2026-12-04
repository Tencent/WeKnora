package service

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type parentSlotsKBRepo struct{ *fakeKBRepo }

func (r parentSlotsKBRepo) GetKnowledgeBaseByIDs(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{r.rows["kb"]}, nil
}

type parentSlotsEmbedder struct {
	embedding.Embedder
	calls atomic.Int64
}

func (e *parentSlotsEmbedder) GetModelName() string { return "parent-slot-test" }
func (e *parentSlotsEmbedder) GetDimensions() int   { return 3 }
func (e *parentSlotsEmbedder) Embed(context.Context, string) ([]float32, error) {
	e.calls.Add(1)
	return []float32{1, 0, 0}, nil
}

type parentSlotsModels struct {
	interfaces.ModelService
	embedder *parentSlotsEmbedder
}

func (m parentSlotsModels) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return m.embedder, nil
}

type parentSlotsEngine struct {
	fakeRetrieveEngineService
	depth atomic.Int64
}

func (e *parentSlotsEngine) Retrieve(_ context.Context, p types.RetrieveParams) ([]*types.RetrieveResult, error) {
	e.depth.Store(int64(p.TopK))
	return []*types.RetrieveResult{{
		Results:             e.canned[:min(len(e.canned), p.TopK)],
		RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: p.RetrieverType,
	}}, nil
}

func TestHybridSearchParentSlotsPreventConcentratedCandidatePool(t *testing.T) {
	service, db := newKnowledgeSharedAccessService(t, nil)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	seedKnowledge(t, db, &types.Knowledge{
		ID: "doc", TenantID: 1, KnowledgeBaseID: "kb", Type: "file", EnableStatus: "enabled",
	})
	engine := &parentSlotsEngine{fakeRetrieveEngineService: fakeRetrieveEngineService{
		engineType: types.PostgresRetrieverEngineType, support: []types.RetrieverType{types.VectorRetrieverType},
	}}
	for i := range 122 {
		parent := "concentrated"
		if i >= 120 {
			parent = fmt.Sprintf("other-%d", i)
		}
		id := fmt.Sprintf("chunk-%03d", i)
		require.NoError(t, db.Create(&types.Chunk{
			ID: id, TenantID: 1, KnowledgeBaseID: "kb", KnowledgeID: "doc",
			ParentChunkID: parent, ChunkType: types.ChunkTypeText, Content: id, IsEnabled: true,
		}).Error)
		engine.canned = append(engine.canned, &types.IndexWithScore{
			ChunkID: id, SourceID: id, KnowledgeID: "doc", KnowledgeBaseID: "kb", IsEnabled: true,
			Score: 1 - float64(i)/200,
		})
	}
	sid := validKBStoreUUID
	repo := parentSlotsKBRepo{newFakeKBRepo()}
	repo.rows["kb"] = &types.KnowledgeBase{
		ID: "kb", TenantID: 1, VectorStoreID: &sid, EmbeddingModelID: "embedding",
		IndexingStrategy: types.IndexingStrategy{VectorEnabled: true},
	}
	embedder := &parentSlotsEmbedder{}
	search := &knowledgeBaseService{
		repo: repo, kgRepo: service.repo, chunkRepo: repository.NewChunkRepository(db),
		modelService:   parentSlotsModels{embedder: embedder},
		retrieveEngine: &fakeFanoutRegistry{byStore: map[string]interfaces.RetrieveEngineService{sid: engine}},
		ownership:      &fakeOwnership{owned: map[string]uint64{sid: 1}},
	}
	params := types.SearchParams{
		QueryText: "query", MatchCount: 3, DisableKeywordsMatch: true, SkipContextEnrichment: true,
	}
	rows, err := search.HybridSearch(newSharedAccessContext(), "kb", params)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.Equal(t, []string{"chunk-000", "chunk-120", "chunk-121"}, parentSlotResultIDs(rows))
	require.Equal(t, int64(1), embedder.calls.Load(), "deep recall must not re-embed the query")
	require.Equal(t, int64(maxRetrievalPoolSize), engine.depth.Load())
	require.Len(t, rows[0].SubChunkID, 119)

	params.ParentSlotAggregation = new(bool)
	params.DiversifyParentCandidates = true
	rows, err = search.HybridSearch(newSharedAccessContext(), "kb", params)
	require.NoError(t, err)
	require.Equal(t, []string{"chunk-000", "chunk-120", "chunk-121"}, parentSlotResultIDs(rows))
	require.Equal(t, int64(2), embedder.calls.Load())

	params.DiversifyParentCandidates = false
	rows, err = search.HybridSearch(newSharedAccessContext(), "kb", params)
	require.NoError(t, err)
	require.Equal(t, []string{"chunk-000", "chunk-001", "chunk-002"}, parentSlotResultIDs(rows))
	require.Equal(t, int64(3), embedder.calls.Load())
	require.Equal(t, int64(types.DefaultRetrievalTopK), engine.depth.Load())
}

func TestHybridSearchRerankParentSlotsAndFallback(t *testing.T) {
	for _, modelID := range []string{"rr-1", ""} {
		models := newRerankModelService()
		models.reranker = &scoredReranker{scores: []float64{.8, .99, .7}}
		search := &knowledgeBaseService{modelService: models}
		candidates := []*types.SearchResult{
			{ID: "a1", ParentChunkID: "a", Content: "alpha", Score: .9},
			{ID: "a2", ParentChunkID: "a", Content: "beta", Score: .8},
			{ID: "b", ParentChunkID: "b-parent", Content: "gamma", Score: .7},
		}
		got := search.rerankCandidatesWithParentSlots(context.Background(), modelID, "query",
			candidates, 0, 2, &types.RerankDiagnostics{}, true)
		require.Len(t, got, 2)
		if modelID == "" {
			require.Equal(t, []string{"a1", "b"}, parentSlotResultIDs(got))
		} else {
			require.Equal(t, []string{"a2", "b"}, parentSlotResultIDs(got))
		}
	}
}

func parentSlotResultIDs(rows []*types.SearchResult) []string {
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func TestSearchParentPoolBoundRetainsOtherDocuments(t *testing.T) {
	var input []*types.IndexWithScore
	for i := range 600 {
		input = append(input, &types.IndexWithScore{
			ChunkID: fmt.Sprintf("large-%d", i), KnowledgeID: "large", KnowledgeBaseID: "kb",
		})
	}
	input = append(input, &types.IndexWithScore{ChunkID: "other", KnowledgeID: "other", KnowledgeBaseID: "kb"})
	pool := boundedSearchCandidatePool(input, diverseParentCandidates)
	require.Len(t, pool, maxRetrievalPoolSize)
	require.Equal(t, "other", pool[1].ChunkID)
	require.Equal(t, "large-1", input[1].ChunkID, "input must remain unchanged")
}
