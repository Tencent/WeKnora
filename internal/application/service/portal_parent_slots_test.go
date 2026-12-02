package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	fixture "github.com/Tencent/WeKnora/internal/testutil/documentaccess"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestPortalSearchParentSlotsUseCanonicalMetadataBeforeTopK(t *testing.T) {
	f := fixture.New(t)
	f.PreparePublished(t)
	s := publishedServiceM7(t, f)
	var original types.Chunk
	require.NoError(t, f.DB.Where("knowledge_base_id=? AND chunk_type=?",
		"public-kb", types.ChunkTypeText).First(&original).Error)
	var candidates []*types.IndexWithScore
	for i := range 5 {
		chunk := original
		chunk.ID = fmt.Sprintf("parent-slot-hit-%02d", i)
		chunk.ParentChunkID = "parent-one"
		if i >= 3 {
			chunk.ParentChunkID = "parent-two"
		}
		chunk.Content = fmt.Sprintf("canonical passage %02d", i)
		chunk.StartAt, chunk.EndAt = i*100, i*100+50
		chunk.SourceLocators = types.SourceLocators{{
			Type: types.SourceLocatorPDF,
			Page: i + 1, BBox: []float64{0.1, 0.2, 0.3, 0.4}, Quote: chunk.Content,
		}}
		require.NoError(t, f.DB.Create(&chunk).Error)
		candidates = append(candidates, &types.IndexWithScore{
			KnowledgeID:     chunk.KnowledgeID,
			KnowledgeBaseID: chunk.KnowledgeBaseID, ChunkID: chunk.ID,
			Content: chunk.Content, SourceType: types.ChunkSourceType,
		})
	}
	chunks := &boundedPortalChunks{ChunkRepository: s.Chunks}
	s.Chunks = chunks
	s.Engine = func(context.Context, access.PortalKBDescriptor) (access.DocumentRetriever, error) {
		return portalV1Driver{f: func(_ context.Context, params types.RetrieveParams) ([]*types.RetrieveResult, error) {
			require.Equal(t, 100, params.TopK, "parent selection cannot widen the Portal admission budget")
			return []*types.RetrieveResult{{Results: candidates}}, nil
		}}, nil
	}
	ctx := fixture.Key("A", 1, 1, true)
	result, err := s.Search(ctx, []string{"public-kb"}, "canonical", "keyword", 2)
	require.NoError(t, err)
	require.Equal(t, 4, chunks.reads)
	require.Len(t, result.Results, 2)
	require.Equal(t, "parent-slot-hit-00", result.Results[0].ChunkID)
	require.Equal(t, []string{"parent-slot-hit-01", "parent-slot-hit-02"}, result.Results[0].SubChunkIDs)
	require.Equal(t, "parent-slot-hit-03", result.Results[1].ChunkID)
	require.Equal(t, types.ChunkTypeText, result.Results[1].ChunkType)
	require.Equal(t, 4, result.Results[1].SourceLocators[0].Page)
	require.Equal(t, 300, result.Results[1].StartAt)
	// New metadata must not introduce consumer mutation of the final response.
	s.Consumers = []func(context.Context, []PortalMCPHit) error{func(_ context.Context, hits []PortalMCPHit) error {
		hits[0].SourceLocators[0].BBox[0] = 9
		hits[0].SubChunkIDs[0] = "mutated"
		return nil
	}}
	result, err = s.Search(ctx, []string{"public-kb"}, "canonical", "keyword", 2)
	require.NoError(t, err)
	require.Equal(t, 0.1, result.Results[0].SourceLocators[0].BBox[0])
	require.Equal(t, "parent-slot-hit-01", result.Results[0].SubChunkIDs[0])
	// A stale sibling cannot be silently collapsed away before its source check.
	candidates[1].Content = "stale index body"
	_, err = s.Search(ctx, []string{"public-kb"}, "canonical", "keyword", 2)
	require.Error(t, err)
	candidates[1].Content = "canonical passage 01"
	require.NoError(t, f.DB.Exec("UPDATE knowledges SET enable_status='disabled' WHERE id=?",
		original.KnowledgeID).Error)
	_, err = s.Search(ctx, []string{"public-kb"}, "canonical", "keyword", 2)
	require.Error(t, err)
}

func TestPortalSourceLocatorsRetainCoordinatesWithoutDestinations(t *testing.T) {
	source := types.SourceLocators{{
		Type: types.SourceLocatorSheet, Sheet: "Rates", RowStart: 7, RowEnd: 8,
		Quote: "rate 12% https://example.com/private?token=secret", BBox: []float64{0.1},
	}}
	out := portalSourceLocators(source)
	require.Equal(t, 7, out[0].RowStart)
	require.Contains(t, out[0].Quote, "rate 12%")
	require.NotContains(t, out[0].Quote, "example.com")
	require.NotContains(t, out[0].Quote, "token")
	require.True(t, out[0].Partial)
	out[0].BBox[0] = 9
	require.Equal(t, 0.1, source[0].BBox[0])
	require.Contains(t, source[0].Quote, "example.com", "stored source evidence is immutable")
}
