package session

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCachedCitationKeepsDocumentMetadata(t *testing.T) {
	t.Parallel()
	original := &types.SearchResult{
		ID: "chunk", KnowledgeID: "document", KnowledgeBaseID: "kb",
		Content: "Identifier 001, limit 12.50%", KnowledgeChannel: "web",
		KnowledgeCustomMetadata: "original_url: https://example.com/spec\nrevision: R15",
		MatchedContent:          "Which release defines limit 12.50%?", KnowledgeDescription: "Release specification",
		ChunkType: "text", ParentChunkID: "parent",
		SourceLocators: types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 7}},
		Metadata:       map[string]string{"page": "7"},
	}
	raw, err := json.Marshal(original)
	require.NoError(t, err)
	var cached map[string]interface{}
	require.NoError(t, json.Unmarshal(raw, &cached))
	got := searchResultFromMap(cached)
	require.Equal(t, original.KnowledgeCustomMetadata, got.KnowledgeCustomMetadata)
	require.Equal(t, original.KnowledgeChannel, got.KnowledgeChannel)
	require.Equal(t, original.MatchedContent, got.MatchedContent)
	require.Equal(t, original.KnowledgeDescription, got.KnowledgeDescription)
	require.Equal(t, original.SourceLocators, got.SourceLocators)
	require.Equal(t, original.Metadata, got.Metadata)
	require.Equal(t, original.ParentChunkID, got.ParentChunkID)
	require.Equal(t, original.KnowledgeBaseID, got.KnowledgeBaseID)
	require.Equal(t, original.Content, got.Content)
}

func TestCachedLegacyCitationNeedsNoNewFields(t *testing.T) {
	t.Parallel()
	got := searchResultFromMap(map[string]interface{}{
		"id": "chunk", "knowledge_id": "document", "content": "001 12.50%",
		"knowledge_custom_metadata": 42, "matched_content": false,
	})
	require.Equal(t, "001 12.50%", got.Content)
	require.Empty(t, got.KnowledgeCustomMetadata)
	require.Empty(t, got.MatchedContent)
	require.Empty(t, got.KnowledgeChannel)
}
