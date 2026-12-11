package tools

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type dataSchemaKnowledgeService struct {
	interfaces.KnowledgeService
	knowledge *types.Knowledge
}

func (s *dataSchemaKnowledgeService) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	if s.knowledge == nil {
		return nil, errors.New("knowledge not found")
	}
	return s.knowledge, nil
}

// A table summary is written as Stored before its vector index is updated to
// Indexed. The schema itself is already complete at that point, so data_schema
// must still return it if the indexing step was interrupted.
func TestDataSchemaReadsStoredTableSummaryChunks(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Chunk{}))
	repo := repository.NewChunkRepository(db)

	knowledge := &types.Knowledge{
		ID: "doc-xlsx", TenantID: 7, KnowledgeBaseID: "kb-data",
		FileType: "xlsx", ParseStatus: types.ParseStatusCompleted,
	}
	chunks := []*types.Chunk{
		{
			ID: "chunk-summary", TenantID: 7, KnowledgeBaseID: "kb-data", KnowledgeID: knowledge.ID,
			Content:    "# Table Summary\n\nTable name: dataset\n\nDevice sales by brand.",
			ChunkIndex: 0, ChunkType: types.ChunkTypeTableSummary, IsEnabled: true,
			Status: int(types.ChunkStatusStored),
		},
		{
			ID: "chunk-columns", TenantID: 7, KnowledgeBaseID: "kb-data", KnowledgeID: knowledge.ID,
			Content:    "# Table Column Information\n\nTable name: dataset\n\n- 品牌: device brand",
			ChunkIndex: 1, ChunkType: types.ChunkTypeTableColumn, IsEnabled: true,
			Status: int(types.ChunkStatusStored),
		},
	}
	require.NoError(t, repo.CreateChunks(context.Background(), chunks))

	tool := NewDataSchemaTool(&dataSchemaKnowledgeService{knowledge: knowledge}, repo)
	args, err := json.Marshal(DataSchemaInput{KnowledgeID: knowledge.ID})
	require.NoError(t, err)
	result, err := tool.Execute(context.Background(), args)
	require.NoError(t, err)
	require.True(t, result.Success)
	require.Contains(t, result.Output, "Device sales by brand.")
	require.Contains(t, result.Output, "品牌: device brand")
	require.Equal(t, "# Table Summary\n\nTable name: dataset\n\nDevice sales by brand.", result.Data["summary"])
	require.Equal(t, "# Table Column Information\n\nTable name: dataset\n\n- 品牌: device brand", result.Data["columns"])
}
