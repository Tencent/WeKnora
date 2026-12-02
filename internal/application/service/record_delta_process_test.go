package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type stableRecordRepo struct {
	parentChildChunkService
	existing []*types.Chunk
	deleted  []string
}

func (r *stableRecordRepo) ListAllChunksByKnowledgeID(context.Context, uint64, string) ([]*types.Chunk, error) {
	return r.existing, nil
}

func (r *stableRecordRepo) DeleteChunks(_ context.Context, _ uint64, ids []string) error {
	r.deleted = append(r.deleted, ids...)
	return nil
}

func TestProcessChunksEmbedsChangedStableRecordsOnly(t *testing.T) {
	unchanged := recordChunk("背包", "上限", "背包不设上限制")
	changed := recordChunk("背包", "名称", "道具名称")
	metadata, ok := recordMetadata(unchanged.SourceLocators, unchanged.Content, "")
	require.True(t, ok)
	repo := &stableRecordRepo{existing: []*types.Chunk{{
		ID: "unchanged", ChunkType: types.ChunkTypeText, Content: unchanged.Content, Metadata: metadata,
	}}}
	engine := &parentChildRetrieveEngine{}
	knowledge := &types.Knowledge{ID: "knowledge-1", TenantID: 1, KnowledgeBaseID: "kb-1", ParseStatus: types.ParseStatusProcessing}
	tenant := &types.Tenant{ID: 1, RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{
		RetrieverType: types.VectorRetrieverType, RetrieverEngineType: types.PostgresRetrieverEngineType,
	}}}}
	svc := &knowledgeService{
		repo: &embedFailureKnowledgeRepo{knowledge: knowledge}, chunkRepo: repo,
		modelService:   parentChildModelService{embedder: parentChildEmbedder{}},
		retrieveEngine: parentChildRetrieveRegistry{engine: engine}, graphEngine: parentChildGraphRepo{},
		tenantRepo: parentChildTenantRepo{}, task: parentChildTaskEnqueuer{},
	}
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 1, EmbeddingModelID: "embedding-1", IndexingStrategy: types.IndexingStrategy{VectorEnabled: true}}
	ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, tenant)
	changed.Content = "道具名称 + 数量"

	err := svc.processChunks(ctx, kb, knowledge, []types.ParsedChunk{unchanged, changed}, ProcessChunksOptions{StableRecords: true})

	require.NoError(t, err)
	require.Len(t, engine.indexed, 1)
	require.Contains(t, engine.indexed[0].Content, "道具名称 + 数量")
	require.NotContains(t, engine.indexed[0].Content, "背包不设上限制")
	require.Empty(t, repo.deleted)
}
