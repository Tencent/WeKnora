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

type reembedPermanentKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	rows map[string]*types.Knowledge
}

func (r *reembedPermanentKnowledgeRepo) GetKnowledgeBatch(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Knowledge, error) {
	out := make([]*types.Knowledge, 0, len(ids))
	for _, id := range ids {
		if row, ok := r.rows[id]; ok {
			out = append(out, row)
		}
	}
	return out, nil
}

func (r *reembedPermanentKnowledgeRepo) GetKnowledgeByID(
	_ context.Context, _ uint64, id string,
) (*types.Knowledge, error) {
	row, ok := r.rows[id]
	if !ok {
		return nil, fmt.Errorf("knowledge %s not found", id)
	}
	return row, nil
}

type reembedPermanentChunkRepo struct {
	interfaces.ChunkRepository
	rows map[string][]*types.Chunk
}

func (r *reembedPermanentChunkRepo) ListChunksByKnowledgeID(
	_ context.Context, _ uint64, knowledgeID string,
) ([]*types.Chunk, error) {
	return r.rows[knowledgeID], nil
}

func (r *reembedPermanentChunkRepo) ListChunksByID(
	_ context.Context, _ uint64, ids []string,
) ([]*types.Chunk, error) {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	out := make([]*types.Chunk, 0, len(ids))
	for _, chunks := range r.rows {
		for _, chunk := range chunks {
			if wanted[chunk.ID] {
				out = append(out, chunk)
			}
		}
	}
	return out, nil
}

type reembedPermanentTenantRepo struct {
	interfaces.TenantRepository
}

func (*reembedPermanentTenantRepo) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	return &types.Tenant{
		ID: id,
		RetrieverEngines: types.RetrieverEngines{
			Engines: []types.RetrieverEngineParams{{
				RetrieverType:       types.VectorRetrieverType,
				RetrieverEngineType: types.SQLiteRetrieverEngineType,
			}},
		},
	}, nil
}

type reembedPermanentEngine struct {
	interfaces.RetrieveEngineService
	batchCalls int
	batchErrs  []error
}

func (*reembedPermanentEngine) EngineType() types.RetrieverEngineType {
	return types.SQLiteRetrieverEngineType
}

func (*reembedPermanentEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}

func (*reembedPermanentEngine) DeleteByChunkIDList(context.Context, []string, int, string) error {
	return nil
}

func (e *reembedPermanentEngine) BatchIndex(
	_ context.Context, _ embedding.Embedder, _ []*types.IndexInfo, _ []types.RetrieverType,
) error {
	call := e.batchCalls
	e.batchCalls++
	if call < len(e.batchErrs) {
		return e.batchErrs[call]
	}
	return nil
}

type reembedPermanentEngineRegistry struct {
	interfaces.RetrieveEngineRegistry
	engine *reembedPermanentEngine
}

func (r reembedPermanentEngineRegistry) GetRetrieveEngineService(
	types.RetrieverEngineType,
) (interfaces.RetrieveEngineService, error) {
	return r.engine, nil
}

func newReembedPermanentFixture(
	t *testing.T, batchErrs ...error,
) (*knowledgeService, *reembedPermanentEngine, *asynq.Task) {
	t.Helper()
	rows := map[string]*types.Knowledge{
		"k1": {
			ID: "k1", TenantID: 7, KnowledgeBaseID: "kb", Title: "k1",
			Type: types.KnowledgeTypeManual, ParseStatus: types.ParseStatusCompleted,
		},
		"k2": {
			ID: "k2", TenantID: 7, KnowledgeBaseID: "kb", Title: "k2",
			Type: types.KnowledgeTypeManual, ParseStatus: types.ParseStatusCompleted,
		},
	}
	chunks := map[string][]*types.Chunk{
		"k1": {{
			ID: "c1", TenantID: 7, KnowledgeID: "k1", KnowledgeBaseID: "kb",
			ChunkType: types.ChunkTypeText, Content: "body", IsEnabled: true,
		}},
		"k2": {{
			ID: "c2", TenantID: 7, KnowledgeID: "k2", KnowledgeBaseID: "kb",
			ChunkType: types.ChunkTypeText, Content: "body", IsEnabled: true,
		}},
	}
	kb := &types.KnowledgeBase{
		ID:               "kb",
		TenantID:         7,
		Name:             "kb",
		Type:             types.KnowledgeBaseTypeDocument,
		EmbeddingModelID: "emb",
		IndexingStrategy: types.DefaultIndexingStrategy(),
	}
	engine := &reembedPermanentEngine{batchErrs: batchErrs}
	svc := &knowledgeService{
		repo:           &reembedPermanentKnowledgeRepo{rows: rows},
		chunkRepo:      &reembedPermanentChunkRepo{rows: chunks},
		kbService:      &documentKBLookup{values: map[string]*types.KnowledgeBase{"kb": kb}},
		tenantRepo:     &reembedPermanentTenantRepo{},
		modelService:   imageEditModels{embedding: &imageEditEmbedding{}},
		retrieveEngine: reembedPermanentEngineRegistry{engine: engine},
	}
	payload, err := json.Marshal(types.KnowledgeListReembedPayload{
		KnowledgeBaseID: "kb",
		TenantID:        7,
		KnowledgeIDs:    []string{"k1", "k2"},
	})
	require.NoError(t, err)
	return svc, engine, asynq.NewTask(types.TypeKnowledgeListReembed, payload)
}

func permanentEmbeddingResponse(statusCode int) error {
	return fmt.Errorf("%w: %w", retriever.ErrPermanentEmbedding, &api.HTTPError{
		StatusCode: statusCode,
		Body:       http.StatusText(statusCode),
	})
}

func TestReembedTaskSkipsRetryAfterServiceWidePermanentError(t *testing.T) {
	for _, status := range []int{
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusGone,
	} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			svc, engine, task := newReembedPermanentFixture(t, permanentEmbeddingResponse(status))

			err := svc.ProcessKnowledgeListReembed(context.Background(), task)

			require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Equal(t, 1, engine.batchCalls,
				"a provider-wide failure stops before the remaining knowledge is processed")
		})
	}
}

func TestReembedTaskContinuesAfterInputSpecificPermanentError(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			svc, engine, task := newReembedPermanentFixture(t, permanentEmbeddingResponse(status))

			err := svc.ProcessKnowledgeListReembed(context.Background(), task)

			require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Equal(t, 2, engine.batchCalls,
				"an input-specific rejection must not skip the remaining knowledge")
		})
	}
}

func TestReembedTaskRetriesWhenAnyFailureIsTransient(t *testing.T) {
	transient := errors.New("vector store timeout")
	svc, engine, task := newReembedPermanentFixture(t,
		permanentEmbeddingResponse(http.StatusBadRequest), transient)

	err := svc.ProcessKnowledgeListReembed(context.Background(), task)

	require.ErrorIs(t, err, retriever.ErrPermanentEmbedding)
	require.ErrorIs(t, err, transient)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 2, engine.batchCalls)
}

func TestReembedTaskRetriesTransientFailures(t *testing.T) {
	transient := errors.New("vector store timeout")
	svc, engine, task := newReembedPermanentFixture(t, transient, transient)

	err := svc.ProcessKnowledgeListReembed(context.Background(), task)

	require.ErrorIs(t, err, transient)
	require.NotErrorIs(t, err, asynq.SkipRetry)
	require.Equal(t, 2, engine.batchCalls)
}
