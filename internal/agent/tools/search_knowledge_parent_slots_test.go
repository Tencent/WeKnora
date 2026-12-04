package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSearchKnowledgeParentSlotsBeforeToolLimit(t *testing.T) {
	for _, mode := range []string{SearchModeHybrid, SearchModeSemantic, SearchModeKeyword} {
		t.Run(mode, func(t *testing.T) {
			rows := []*types.SearchResult{
				{
					ID: "a1", ParentChunkID: "a", KnowledgeID: "doc-a", KnowledgeBaseID: "kb",
					Content: "alpha request timeout", Score: .99, ChunkIndex: 1,
					ChunkType: "text", StartAt: 10, EndAt: 31,
				},
				{
					ID: "a2", ParentChunkID: "a", KnowledgeID: "doc-a", KnowledgeBaseID: "kb",
					Content: "beta compiler configuration", Score: .98, ChunkIndex: 2,
					ChunkType: "text", StartAt: 50, EndAt: 77,
				},
				{
					ID: "b1", ParentChunkID: "b", KnowledgeID: "doc-b", KnowledgeBaseID: "kb",
					Content: "gamma deployment resources", Score: .8, ChunkIndex: 1, ChunkType: "text",
				},
			}
			tool := NewSearchKnowledgeTool(&stubKnowledgeBaseService{results: rows}, nil, nil,
				types.SearchTargets{{KnowledgeBaseID: "kb", TenantID: 1}}, nil, nil)
			args := json.RawMessage(fmt.Sprintf(`{"query":"request","mode":%q,"limit":2}`, mode))
			res, err := tool.Execute(context.Background(), args)
			require.NoError(t, err)
			require.True(t, res.Success)
			got := res.Data["results"].([]map[string]interface{})
			require.Len(t, got, 2)
			require.Equal(t, "a1", got[0]["chunk_id"])
			if mode == SearchModeKeyword {
				require.Equal(t, "a2", got[1]["chunk_id"], "literal keyword search keeps matching sibling chunks")
			} else {
				require.Equal(t, "b1", got[1]["chunk_id"], "another parent must not be crowded out")
				require.Equal(t, []string{"a2"}, got[0]["sub_chunk_id"])
			}
			require.Equal(t, "text", got[0]["chunk_type"])
			require.Equal(t, 10, got[0]["start_at"])
			require.Nil(t, rows[0].SubChunkID, "tool must not mutate repository rows")
		})
	}
}

func TestParentSlotToolMetadataUsesScopedKnowledgeBase(t *testing.T) {
	rows := []*searchResultWithMeta{
		{
			SearchResult:    &types.SearchResult{ID: "a", ParentChunkID: "p", KnowledgeID: "doc", Score: .9},
			KnowledgeBaseID: "kb-a", SourceQuery: "first",
		},
		{
			SearchResult:    &types.SearchResult{ID: "b", ParentChunkID: "p", KnowledgeID: "doc", Score: .8},
			KnowledgeBaseID: "kb-b", SourceQuery: "second",
		},
	}
	got := collapseParentResultSlots(rows)
	require.Len(t, got, 2)
	require.Equal(t, "kb-a", got[0].KnowledgeBaseID)
	require.Equal(t, "kb-b", got[1].KnowledgeBaseID)
	require.Equal(t, "second", got[1].SourceQuery)
}
