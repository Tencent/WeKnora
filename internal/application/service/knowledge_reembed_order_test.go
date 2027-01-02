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

// faqSourceEngine holds index entries keyed by SourceID, the way an FAQ in
// separate question-index mode stores one entry per question.
type faqSourceEngine struct {
	interfaces.RetrieveEngineService
	calls   []string
	deleted []string
	indexed []string
	entries map[string]string // source ID -> indexed content
}

func (*faqSourceEngine) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (*faqSourceEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (e *faqSourceEngine) DeleteBySourceIDList(_ context.Context, ids []string, _ int, _ string) error {
	e.calls = append(e.calls, "delete")
	e.deleted = append(e.deleted, ids...)
	for _, id := range ids {
		delete(e.entries, id)
	}
	return nil
}

func (e *faqSourceEngine) BatchIndex(
	ctx context.Context, model embedding.Embedder, items []*types.IndexInfo, _ []types.RetrieverType,
) error {
	e.calls = append(e.calls, "index")
	texts := make([]string, len(items))
	for i, item := range items {
		texts[i] = item.Content
	}
	if _, err := model.BatchEmbedWithPool(ctx, model, texts); err != nil {
		return err
	}
	for _, item := range items {
		e.indexed = append(e.indexed, item.SourceID)
		e.entries[item.SourceID] = item.Content
	}
	return nil
}

type faqSourceKnowledgeRepo struct {
	interfaces.KnowledgeRepository
}

func (*faqSourceKnowledgeRepo) UpdateKnowledge(context.Context, *types.Knowledge) error { return nil }

// newIncrementalFAQFixture wires incrementalIndexFAQEntry to a store holding
// the entries of FAQ "c1": its standard question and the similar questions
// "forgot password" and "lost password", all indexed with the answer "old".
func newIncrementalFAQFixture(
	embedder embedding.Embedder,
) (*knowledgeService, *faqSourceEngine, context.Context, *types.KnowledgeBase) {
	svc, _, ctx := newReembedOrderFixture(embedder)
	engine := &faqSourceEngine{entries: map[string]string{
		"c1":                                    "reset password\nold",
		"c1-" + hashQuestion("forgot password"): "forgot password\nold",
		"c1-" + hashQuestion("lost password"):   "lost password\nold",
	}}
	svc.retrieveEngine = reembedOrderRegistry{engine: engine}
	svc.repo = &faqSourceKnowledgeRepo{}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 1, Type: types.KnowledgeBaseTypeFAQ,
		FAQConfig: &types.FAQConfig{
			IndexMode:         types.FAQIndexModeQuestionAnswer,
			QuestionIndexMode: types.FAQQuestionIndexModeSeparate,
		},
	}
	return svc, engine, ctx, kb
}

func incrementalFAQChunk() *types.Chunk {
	return &types.Chunk{
		ID: "c1", KnowledgeID: "faq-doc", KnowledgeBaseID: "kb",
		ChunkType: types.ChunkTypeFAQ, IsEnabled: true,
	}
}

// Editing an FAQ entry's answer re-embeds its questions. A failed embedding
// call must leave their entries in place, so the entry stays searchable,
// while a similar question the edit removed is still deleted.
func TestIncrementalIndexFAQEntryKeepsEntriesWhenEmbeddingFails(t *testing.T) {
	embedder := &reembedOrderEmbedder{err: &api.HTTPError{StatusCode: http.StatusBadRequest}}
	svc, engine, ctx, kb := newIncrementalFAQFixture(embedder)

	err := svc.incrementalIndexFAQEntry(ctx, kb, &types.Knowledge{ID: "faq-doc"}, incrementalFAQChunk(), embedder,
		"reset password", []string{"forgot password", "lost password"}, []string{"old"},
		&types.FAQChunkMetadata{
			StandardQuestion: "reset password",
			SimilarQuestions: []string{"forgot password"},
			Answers:          []string{"new"},
		})

	require.Error(t, err)
	require.Equal(t, map[string]string{
		"c1":                                    "reset password\nold",
		"c1-" + hashQuestion("forgot password"): "forgot password\nold",
	}, engine.entries, "the re-embedded questions keep their entries; the removed one is gone")
	require.Equal(t, []string{"delete"}, engine.calls, "only the removed similar question was deleted")
	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
}

func TestIncrementalIndexFAQEntryReplacesEntriesOnceEmbeddingSucceeds(t *testing.T) {
	embedder := &reembedOrderEmbedder{}
	svc, engine, ctx, kb := newIncrementalFAQFixture(embedder)

	err := svc.incrementalIndexFAQEntry(ctx, kb, &types.Knowledge{ID: "faq-doc"}, incrementalFAQChunk(), embedder,
		"reset password", []string{"forgot password", "lost password"}, []string{"old"},
		&types.FAQChunkMetadata{
			StandardQuestion: "reset password",
			SimilarQuestions: []string{"forgot password"},
			Answers:          []string{"new"},
		})

	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"c1":                                    "reset password\nnew",
		"c1-" + hashQuestion("forgot password"): "forgot password\nnew",
	}, engine.entries)
}

// Adding a similar question indexes only that question: the entries that did
// not change are neither deleted nor re-embedded.
func TestIncrementalIndexFAQEntryLeavesUnchangedEntriesAlone(t *testing.T) {
	embedder := &reembedOrderEmbedder{}
	svc, engine, ctx, kb := newIncrementalFAQFixture(embedder)

	err := svc.incrementalIndexFAQEntry(ctx, kb, &types.Knowledge{ID: "faq-doc"}, incrementalFAQChunk(), embedder,
		"reset password", []string{"forgot password", "lost password"}, []string{"old"},
		&types.FAQChunkMetadata{
			StandardQuestion: "reset password",
			SimilarQuestions: []string{"forgot password", "lost password", "change password"},
			Answers:          []string{"old"},
		})

	require.NoError(t, err)
	added := "c1-" + hashQuestion("change password")
	require.Equal(t, []string{added}, engine.deleted, "only the new question's slot is cleared")
	require.Equal(t, []string{added}, engine.indexed, "only the new question is embedded")
	require.Equal(t, map[string]string{
		"c1":                                    "reset password\nold",
		"c1-" + hashQuestion("forgot password"): "forgot password\nold",
		"c1-" + hashQuestion("lost password"):   "lost password\nold",
		"c1-" + hashQuestion("change password"): "change password\nold",
	}, engine.entries)
}
