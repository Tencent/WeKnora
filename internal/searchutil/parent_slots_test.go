package searchutil

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestCollapseParentSlotsPreservesBestChildAndSource(t *testing.T) {
	rows := []*types.SearchResult{
		{ID: "a", ParentChunkID: "p", KnowledgeID: "doc", Score: -.8},
		{ID: "b", ParentChunkID: "p", KnowledgeID: "doc", Score: -.2, Content: "edited row", StartAt: 10, EndAt: 20},
		{ID: "c", ParentChunkID: "other", KnowledgeID: "doc", Score: -.4},
	}
	got := CollapseParentSlots(rows)
	require.Len(t, got, 2)
	require.Equal(t, "b", got[0].ID)
	require.Equal(t, -.2, got[0].Score)
	require.Equal(t, "edited row", got[0].Content)
	require.Equal(t, 10, got[0].StartAt)
	require.Equal(t, 20, got[0].EndAt)
	require.Equal(t, []string{"a"}, got[0].SubChunkID)
	got[0].SubChunkID[0] = "changed"
	got[0].Content = "changed"
	require.Nil(t, rows[1].SubChunkID)
	require.Equal(t, "edited row", rows[1].Content)
}

func TestCollapseParentSlotsResolvedParentAndScope(t *testing.T) {
	rows := []*types.SearchResult{
		nil,
		{ID: "child", ParentChunkID: "p", KnowledgeBaseID: "kb", KnowledgeID: "a", Score: .9},
		{
			ID: "p", KnowledgeBaseID: "kb", KnowledgeID: "a", Score: .1, Content: "parent body",
			MatchType: types.MatchTypeParentChunk, SubChunkID: []string{"child", "", "p"},
		},
		{ID: "other-doc", ParentChunkID: "p", KnowledgeBaseID: "kb", KnowledgeID: "b", Score: .8},
		{ID: "other-kb", ParentChunkID: "p", KnowledgeBaseID: "other", KnowledgeID: "a", Score: .7},
		{Content: "missing id 1"},
		{Content: "missing id 2"},
	}
	got := CollapseParentSlots(rows)
	require.Len(t, got, 5)
	require.Equal(t, "p", got[0].ID)
	require.Equal(t, "parent body", got[0].Content)
	require.Equal(t, .9, got[0].Score)
	require.Equal(t, []string{"child"}, got[0].SubChunkID)
	require.Equal(t, .1, rows[2].Score)
	require.Equal(t, "other-doc", got[1].ID)
	require.Equal(t, "other-kb", got[2].ID)
}
