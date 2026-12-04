package chatpipeline

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGraphCitationKeepsDocumentMetadata(t *testing.T) {
	t.Parallel()
	knowledge := &types.Knowledge{
		ID: "document", Title: "Specification", FileName: "specification.md",
		Description: "Release specification", Source: "api", Channel: "web", KnowledgeBaseID: "kb",
		CustomMetadata: types.JSON(`{"revision":"R15","original_url":"https://example.com/spec"}`),
	}
	chunk := &types.Chunk{
		ID: "chunk", KnowledgeID: "document", Content: "Identifier 001, limit 12.50%",
		ChunkType: types.ChunkTypeText, ParentChunkID: "parent", ContentRevision: 3,
		StartAt: 10, EndAt: 44,
		SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 7}},
	}
	got := chunk2SearchResult(chunk, knowledge)
	require.Equal(t, "original_url: https://example.com/spec\nrevision: R15", got.KnowledgeCustomMetadata)
	require.Equal(t, knowledge.Description, got.KnowledgeDescription)
	require.Equal(t, knowledge.Channel, got.KnowledgeChannel)
	require.Equal(t, knowledge.KnowledgeBaseID, got.KnowledgeBaseID)
	require.Equal(t, chunk.Content, got.Content)
	require.Equal(t, chunk.ContentRevision, got.ContentRevision)
	require.Equal(t, chunk.SourceLocators, got.SourceLocators)
	require.Equal(t, chunk.ParentChunkID, got.ParentChunkID)
	require.Equal(t, types.MatchTypeGraph, got.MatchType)
	require.Zero(t, got.Score, "graph hits must not acquire fabricated similarity scores")
}
