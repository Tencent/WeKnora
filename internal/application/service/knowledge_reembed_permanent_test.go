package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type reembedScopeRepo struct {
	interfaces.KnowledgeRepository
	rows map[string]*types.Knowledge
}

func (r *reembedScopeRepo) GetKnowledgeBatch(_ context.Context, _ uint64, ids []string) ([]*types.Knowledge, error) {
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if row, ok := r.rows[id]; ok {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *reembedScopeRepo) GetKnowledgeByID(_ context.Context, _ uint64, id string) (*types.Knowledge, error) {
	if row, ok := r.rows[id]; ok {
		return row, nil
	}
	return nil, fmt.Errorf("knowledge %s not found", id)
}

type reembedChunkListRepo struct {
	interfaces.ChunkRepository
	rows map[string][]*types.Chunk
}

func (r *reembedChunkListRepo) ListChunksByKnowledgeID(
	_ context.Context, _ uint64, knowledgeID string,
) ([]*types.Chunk, error) {
	return r.rows[knowledgeID], nil
}

func (r *reembedChunkListRepo) ListChunksByID(_ context.Context, _ uint64, ids []string) ([]*types.Chunk, error) {
	out := make([]*types.Chunk, 0, len(ids))
	for _, knowledgeID := range mapsKeys(r.rows) {
		for _, chunk := range r.rows[knowledgeID] {
			for _, id := range ids {
				if chunk.ID == id {
					out = append(out, chunk)
				}
			}
		}
	}
	return out, nil
}

func mapsKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

type reembedTenantLookup struct {
	interfaces.TenantRepository
	tenant *types.Tenant
}

func (r *reembedTenantLookup) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	tenant := r.tenant
	if tenant == nil {
		tenant = &types.Tenant{ID: id}
	}
	return tenant, nil
}

type reembedEngineFake struct {
	interfaces.RetrieveEngineService
	batchCalls  int
	deleteCalls int
	batchErrs   []error
}

func (e *reembedEngineFake) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (e *reembedEngineFake) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (e *reembedEngineFake) Retrieve(
	_ context.Context, _ types.RetrieveParams,
) ([]*types.RetrieveResult, error) {
	return nil, nil
}

func (e *reembedEngineFake) DeleteByChunkIDList(context.Context, []string, int, string) error {
	e.deleteCalls++
	return nil
}

func (e *reembedEngineFake) BatchIndex(
	_ context.Context, _ embedding.Embedder, _ []*types.IndexInfo, _ []types.RetrieverType,
) error {
	call := e.batchCalls
	e.batchCalls++
	if call < len(e.batchErrs) {
		return e.batchErrs[call]
	}
	return nil
}

type reembedEngineRegistry struct {
	interfaces.RetrieveEngineRegistry
	engine *reembedEngineFake
}

func (r reembedEngineRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

func newReembedPermanentFixture(
	t *testing.T, batchErrs ...error,
) (*knowledgeService, *reembedEngineFake, *asynq.Task) {
	t.Helper()
	knowledge := func(id string) *types.Knowledge {
		return &types.Knowledge{
			ID: id, TenantID: 7, KnowledgeBaseID: "kb",
			Title: id, Type: types.KnowledgeTypeManual,
			ParseStatus: types.ParseStatusCompleted,
		}
	}
	chunk := func(id, knowledgeID string) *types.Chunk {
		return &types.Chunk{
			ID: id, TenantID: 7, KnowledgeID: knowledgeID, KnowledgeBaseID: "kb",
			ChunkType: types.ChunkTypeText, Content: "body", IsEnabled: true,
		}
	}
	engine := &reembedEngineFake{batchErrs: batchErrs}
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 7, Name: "kb",
		Type:             types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "emb",
		VectorStoreID:    nil,
		IndexingStrategy: types.DefaultIndexingStrategy(),
	}
	svc := &knowledgeService{
		repo: &reembedScopeRepo{rows: map[string]*types.Knowledge{
			"k1": knowledge("k1"), "k2": knowledge("k2"),
		}},
		chunkRepo: &reembedChunkListRepo{rows: map[string][]*types.Chunk{
			"k1": {chunk("c1", "k1")},
			"k2": {chunk("c2", "k2")},
		}},
		kbService: &documentKBLookup{values: map[string]*types.KnowledgeBase{"kb": kb}},
		tenantRepo: &reembedTenantLookup{tenant: &types.Tenant{
			ID: 7,
			RetrieverEngines: types.RetrieverEngines{
				Engines: []types.RetrieverEngineParams{{
					RetrieverType:       types.VectorRetrieverType,
					RetrieverEngineType: types.SQLiteRetrieverEngineType,
				}},
			},
		}},
		modelService:   imageEditModels{embedding: &imageEditEmbedding{}},
		retrieveEngine: reembedEngineRegistry{engine: engine},
	}
	payload, err := json.Marshal(types.KnowledgeListReembedPayload{
		KnowledgeBaseID: "kb", TenantID: 7, KnowledgeIDs: []string{"k1", "k2"},
	})
	require.NoError(t, err)
	return svc, engine, asynq.NewTask(types.TypeKnowledgeListReembed, payload)
}

func permanentEmbeddingFailure(statusCode int, body string) error {
	return fmt.Errorf("%w: %w", retriever.ErrPermanentEmbedding, &api.HTTPError{
		StatusCode: statusCode, Body: body,
	})
}

func TestReembedTaskStopsOnServiceWidePermanentEmbeddingError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"401 unauthorized", http.StatusUnauthorized},
		{"403 forbidden", http.StatusForbidden},
		{"404 model missing", http.StatusNotFound},
		{"410 model retired", http.StatusGone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, engine, task := newReembedPermanentFixture(t,
				permanentEmbeddingFailure(tc.status, tc.name))

			err := svc.ProcessKnowledgeListReembed(context.Background(), task)

			require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Equal(t, 1, engine.batchCalls,
				"a provider-wide permanent failure must stop the task before the next knowledge")
		})
	}
}

func TestReembedTaskContinuesAfterRequestSpecificPermanentEmbeddingError(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
	}{
		{"400 bad request", http.StatusBadRequest},
		{"422 unprocessable", http.StatusUnprocessableEntity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, engine, task := newReembedPermanentFixture(t,
				permanentEmbeddingFailure(tc.status, tc.name))

			err := svc.ProcessKnowledgeListReembed(context.Background(), task)

			require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Equal(t, 2, engine.batchCalls,
				"a request-specific permanent failure must not skip the remaining knowledge")
		})
	}
}

func TestReembedTaskRetriesWhenAnyFailureIsTransient(t *testing.T) {
	transient := errors.New("vector store timeout")
	svc, engine, task := newReembedPermanentFixture(t,
		permanentEmbeddingFailure(http.StatusBadRequest, "content rejected"), transient)

	err := svc.ProcessKnowledgeListReembed(context.Background(), task)

	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.ErrorIs(t, err, transient)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 2, engine.batchCalls,
		"remaining knowledge is processed and transient failures keep the task retryable")
}

func TestReembedTaskStillRetriesTransientFailures(t *testing.T) {
	transient := errors.New("vector store timeout")
	svc, engine, task := newReembedPermanentFixture(t, transient, transient)

	err := svc.ProcessKnowledgeListReembed(context.Background(), task)

	require.ErrorIs(t, err, transient)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 2, engine.batchCalls,
		"transient failures keep processing the remaining knowledge")
}
