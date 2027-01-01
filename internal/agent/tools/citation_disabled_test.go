package tools

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRetrievalToolsMarkNonCitableDocuments(t *testing.T) {
	guideline := &types.Knowledge{ID: "doc-1", Title: "Guidelines", CustomMetadata: types.JSON(`{"citable":false}`)}
	source := &types.Knowledge{ID: "doc-2", Title: "Handbook"}

	flag := func(data map[string]interface{}, key string) interface{} {
		rows, ok := data[key].([]map[string]interface{})
		require.True(t, ok)
		require.Len(t, rows, 1)
		return rows[0]["citation_disabled"]
	}
	read := func(doc *types.Knowledge) interface{} {
		rows := []readChunkRow{{chunk: &types.Chunk{ID: "chunk-1", KnowledgeID: doc.ID, Content: "body"}}}
		return flag((&ReadDocumentTool{}).buildData(doc, 1, rows), "chunks")
	}
	require.Equal(t, true, read(guideline))
	require.Nil(t, read(source))

	search := func(doc *types.Knowledge) interface{} {
		result := (&SearchKnowledgeTool{}).formatOutput(context.Background(), []*searchResultWithMeta{{
			SearchResult: &types.SearchResult{
				ID: "chunk-1", KnowledgeID: doc.ID, Content: "body", CitationDisabled: doc.CitationDisabled(),
			},
		}}, []string{"kb-1"}, "query", "hybrid")
		return flag(result.Data, "results")
	}
	require.Equal(t, true, search(guideline))
	require.Nil(t, search(source))
}
