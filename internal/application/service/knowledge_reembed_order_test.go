package service

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// reembedOrderEngine holds the entries a document currently has, so a test
// can see whether a failed re-embed left them alone.
type reembedOrderEngine struct {
	interfaces.RetrieveEngineService
	calls   []string
	deleted []string
	entries map[string]bool // chunk ID -> indexed
	vectors int
}

func (*reembedOrderEngine) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (*reembedOrderEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (e *reembedOrderEngine) DeleteByChunkIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.calls = append(e.calls, "delete")
	e.deleted = append(e.deleted, ids...)
	for _, id := range ids {
		delete(e.entries, id)
	}
	return nil
}

func (e *reembedOrderEngine) BatchIndex(
	ctx context.Context, model embedding.Embedder, items []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.calls = append(e.calls, "index")
	texts := make([]string, len(items))
	for i, item := range items {
		texts[i] = item.Content
	}
	vectors, err := model.BatchEmbedWithPool(ctx, model, texts)
	if err != nil {
		return err
	}
	e.vectors = len(vectors)
	for _, item := range items {
		e.entries[item.ChunkID] = true
	}
	return nil
}

func (e *reembedOrderEngine) indexed() []string {
	ids := make([]string, 0, len(e.entries))
	for id := range e.entries {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

type reembedOrderEmbedder struct {
	embedding.Embedder
	err error
}

func (e *reembedOrderEmbedder) BatchEmbedWithPool(
	_ context.Context, _ embedding.Embedder, texts []string,
) ([][]float32, error) {
	if e.err != nil {
		return nil, e.err
	}
	vectors := make([][]float32, len(texts))
	for i := range vectors {
		vectors[i] = []float32{1}
	}
	return vectors, nil
}

func (*reembedOrderEmbedder) GetDimensions() int { return 1 }

type reembedOrderModels struct {
	interfaces.ModelService
	embedder embedding.Embedder
}

func (m reembedOrderModels) GetEmbeddingModel(context.Context, string) (embedding.Embedder, error) {
	return m.embedder, nil
}

type reembedOrderKnowledgeRepo struct {
	interfaces.KnowledgeRepository
}

func (*reembedOrderKnowledgeRepo) GetKnowledgeByID(_ context.Context, _ uint64, id string) (*types.Knowledge, error) {
	return &types.Knowledge{ID: id, Title: "title"}, nil
}

type reembedOrderRegistry struct {
	interfaces.RetrieveEngineRegistry
	engine interfaces.RetrieveEngineService
}

func (r reembedOrderRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

// newReembedOrderFixture wires updateChunkVector to a store that holds the
// entries of two enabled chunks, with every call recorded.
func newReembedOrderFixture(embedder embedding.Embedder) (*knowledgeService, *reembedOrderEngine, context.Context) {
	engine := &reembedOrderEngine{entries: map[string]bool{"c1": true, "c2": true}}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "emb", IndexingStrategy: types.DefaultIndexingStrategy(),
	}
	svc := &knowledgeService{
		repo:           &reembedOrderKnowledgeRepo{},
		kbService:      &documentKBLookup{values: map[string]*types.KnowledgeBase{"kb": kb}},
		modelService:   reembedOrderModels{embedder: embedder},
		retrieveEngine: reembedOrderRegistry{engine: engine},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
		RetrieverEngines: types.RetrieverEngines{
			Engines: []types.RetrieverEngineParams{{
				RetrieverType:       types.VectorRetrieverType,
				RetrieverEngineType: types.SQLiteRetrieverEngineType,
			}},
		},
	})
	return svc, engine, ctx
}

func reembedOrderChunks() []*types.Chunk {
	return []*types.Chunk{
		{
			ID: "c1", TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb",
			ChunkType: types.ChunkTypeText, Content: "first", IsEnabled: true,
		},
		{
			ID: "c2", TenantID: 1, KnowledgeID: "k1", KnowledgeBaseID: "kb",
			ChunkType: types.ChunkTypeText, Content: "second", IsEnabled: true,
		},
	}
}

// A re-embed that fails at the embedding call must leave the document's
// entries alone. They used to be deleted first, so one failed call left a
// document without its entries while its parse status still read completed.
func TestUpdateChunkVectorKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	// A 4xx fails at once; a 5xx would only add the backoff sleeps before
	// the same return.
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	svc, engine, ctx := newReembedOrderFixture(embedder)

	err := svc.updateChunkVector(ctx, "kb", reembedOrderChunks())

	require.Empty(t, engine.calls, "nothing was deleted or saved")
	require.Equal(t, []string{"c1", "c2"}, engine.indexed(), "the entries in place before the attempt are still there")
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
}

// The retry after a failed attempt starts from the same state and completes
// the replacement.
func TestUpdateChunkVectorReplacesEntriesOnceEmbeddingSucceeds(t *testing.T) {
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	svc, engine, ctx := newReembedOrderFixture(embedder)
	require.Error(t, svc.updateChunkVector(ctx, "kb", reembedOrderChunks()))
	embedder.err = nil

	require.NoError(t, svc.updateChunkVector(ctx, "kb", reembedOrderChunks()))

	require.Equal(t, []string{"delete", "index"}, engine.calls, "only the successful attempt touched the store")
	require.Equal(t, []string{"c1", "c2"}, engine.deleted)
	require.Equal(t, 2, engine.vectors, "each row is saved with its vector")
	require.Equal(t, []string{"c1", "c2"}, engine.indexed())
}

// FAQ knowledge bases are re-embedded through their own path. It must keep
// the entries the same way.
func TestReembedFAQChunksKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	svc, engine, ctx := newReembedOrderFixture(embedder)
	composite, err := retriever.NewCompositeRetrieveEngine(reembedOrderRegistry{engine: engine},
		[]types.RetrieverEngineParams{{
			RetrieverType: types.VectorRetrieverType, RetrieverEngineType: types.SQLiteRetrieverEngineType,
		}})
	require.NoError(t, err)
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeFAQ}
	faq := []*types.Chunk{{
		ID: "c1", KnowledgeBaseID: "kb", ChunkType: types.ChunkTypeFAQ,
		Content: "How do I reset a password?", IsEnabled: true,
	}}

	require.Error(t, svc.reembedFAQChunks(ctx, composite, embedder, kb, faq))

	require.Empty(t, engine.calls, "nothing was deleted or saved")
	require.Equal(t, []string{"c1", "c2"}, engine.indexed(), "the entries in place before the attempt are still there")

	embedder.err = nil
	require.NoError(t, svc.reembedFAQChunks(ctx, composite, embedder, kb, faq))

	require.Equal(t, []string{"delete", "index"}, engine.calls, "only the successful attempt touched the store")
	require.Equal(t, []string{"c1"}, engine.deleted)
	require.Equal(t, 1, engine.vectors)
}

type reembedOrderKBRepo struct {
	interfaces.KnowledgeBaseRepository
	kb *types.KnowledgeBase
}

func (r reembedOrderKBRepo) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return r.kb, nil
}

// Single-chunk sync (editing a chunk) shares the same embed-before-delete rule.
func TestSyncChunkIndexKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	ksvc, engine, ctx := newReembedOrderFixture(embedder)
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "emb", IndexingStrategy: types.DefaultIndexingStrategy(),
	}
	csvc := &chunkService{
		kbRepository:   reembedOrderKBRepo{kb: kb},
		knowledgeRepo:  ksvc.repo,
		modelService:   ksvc.modelService,
		retrieveEngine: ksvc.retrieveEngine,
	}
	chunk := reembedOrderChunks()[0]

	err := csvc.syncChunkIndex(ctx, chunk)
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.Empty(t, engine.calls, "nothing was deleted or saved")
	require.Equal(t, []string{"c1", "c2"}, engine.indexed())

	embedder.err = nil
	require.NoError(t, csvc.syncChunkIndex(ctx, chunk))
	require.Equal(t, []string{"delete", "index"}, engine.calls)
	require.Equal(t, []string{"c1"}, engine.deleted)
	require.Equal(t, 1, engine.vectors)
}

// Updating an FAQ entry through indexFAQChunks(faqIndexUpdate) must also keep
// existing index rows when embedding fails.
func TestIndexFAQChunksUpdateKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	svc, engine, ctx := newReembedOrderFixture(embedder)
	kb := &types.KnowledgeBase{ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeFAQ}
	doc := &types.Knowledge{ID: "faq-doc", TenantID: 1, KnowledgeBaseID: "kb"}
	faq := []*types.Chunk{{
		ID: "c1", KnowledgeBaseID: "kb", ChunkType: types.ChunkTypeFAQ,
		Content: "How do I reset a password?", IsEnabled: true,
	}}

	err := svc.indexFAQChunks(ctx, kb, doc, faq, embedder, faqIndexUpdate)
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.Empty(t, engine.calls, "nothing was deleted or saved")
	require.Equal(t, []string{"c1", "c2"}, engine.indexed())
}
