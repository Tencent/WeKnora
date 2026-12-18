package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type recordingTenantEmbeddingModelService struct {
	interfaces.ModelService
	embedder        embedding.Embedder
	sameTenantErr   error
	sameTenantCalls int
	forTenantCalls  int
	lastModelID     string
	lastTenantID    uint64
}

func (s *recordingTenantEmbeddingModelService) GetEmbeddingModel(
	_ context.Context, modelID string,
) (embedding.Embedder, error) {
	s.sameTenantCalls++
	s.lastModelID = modelID
	if s.sameTenantErr != nil {
		return nil, s.sameTenantErr
	}
	return s.embedder, nil
}

func (s *recordingTenantEmbeddingModelService) GetEmbeddingModelForTenant(
	_ context.Context, modelID string, tenantID uint64,
) (embedding.Embedder, error) {
	s.forTenantCalls++
	s.lastModelID = modelID
	s.lastTenantID = tenantID
	if tenantID != 1 {
		return nil, errors.New("model not found")
	}
	return s.embedder, nil
}

func TestGetEmbeddingModelForTenantRouting(t *testing.T) {
	stub := parentChildEmbedder{}

	t.Run("cross-tenant context routes to GetEmbeddingModelForTenant", func(t *testing.T) {
		svc := &recordingTenantEmbeddingModelService{
			embedder:      stub,
			sameTenantErr: errors.New("model not found"),
		}
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))

		got, err := getEmbeddingModelForTenant(ctx, svc, "emb-1", 1)
		require.NoError(t, err)
		require.Equal(t, stub, got)
		require.Equal(t, 0, svc.sameTenantCalls)
		require.Equal(t, 1, svc.forTenantCalls)
		require.Equal(t, "emb-1", svc.lastModelID)
		require.Equal(t, uint64(1), svc.lastTenantID)
	})

	t.Run("same-tenant context uses GetEmbeddingModel", func(t *testing.T) {
		svc := &recordingTenantEmbeddingModelService{embedder: stub}
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

		got, err := getEmbeddingModelForTenant(ctx, svc, "emb-1", 1)
		require.NoError(t, err)
		require.Equal(t, stub, got)
		require.Equal(t, 1, svc.sameTenantCalls)
		require.Equal(t, 0, svc.forTenantCalls)
	})

	t.Run("missing context tenant falls back to GetEmbeddingModel", func(t *testing.T) {
		svc := &recordingTenantEmbeddingModelService{embedder: stub}

		got, err := getEmbeddingModelForTenant(context.Background(), svc, "emb-1", 1)
		require.NoError(t, err)
		require.Equal(t, stub, got)
		require.Equal(t, 1, svc.sameTenantCalls)
		require.Equal(t, 0, svc.forTenantCalls)
	})

	t.Run("zero owner tenant falls back to GetEmbeddingModel", func(t *testing.T) {
		svc := &recordingTenantEmbeddingModelService{embedder: stub}
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))

		got, err := getEmbeddingModelForTenant(ctx, svc, "emb-1", 0)
		require.NoError(t, err)
		require.Equal(t, stub, got)
		require.Equal(t, 1, svc.sameTenantCalls)
		require.Equal(t, 0, svc.forTenantCalls)
	})
}

func TestProcessChunksUsesOwnerTenantEmbeddingModel(t *testing.T) {
	ctx, svc, kb, knowledge, chunks, engine, tenantRepo := chunkIndexWindowFixture(context.Background(), 1)
	tenantRepo.tenant.StorageQuota = 1024 * 1024
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(2))
	kb.TenantID = 1
	kb.EmbeddingModelID = "embedding-owner"
	knowledge.TenantID = 1

	modelSvc := &recordingTenantEmbeddingModelService{
		embedder:      parentChildEmbedder{},
		sameTenantErr: errors.New("model not found"),
	}
	svc.modelService = modelSvc

	require.NoError(t, svc.processChunks(ctx, kb, knowledge, chunks))
	require.Equal(t, 0, modelSvc.sameTenantCalls)
	require.Equal(t, 1, modelSvc.forTenantCalls)
	require.Equal(t, uint64(1), modelSvc.lastTenantID)
	require.Equal(t, "embedding-owner", modelSvc.lastModelID)
	require.Len(t, engine.indexed, 1)
}
