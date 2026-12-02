package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSortChunksForSummaryUsesChunkIndexAfterEdits(t *testing.T) {
	t.Parallel()
	chunks := []*types.Chunk{
		{ID: "b", ChunkIndex: 2, StartAt: 0, Content: "second"},
		{ID: "a", ChunkIndex: 1, StartAt: 100, Content: "first", ContentRevision: 1},
	}

	sorted := sortChunksForSummary(chunks)

	if len(sorted) != 2 || sorted[0].ID != "a" || sorted[1].ID != "b" {
		t.Fatalf("edited chunks should sort by chunk index, got %#v", sorted)
	}
}

func TestManualSummaryChunksAppendAfterMergedSource(t *testing.T) {
	note := &types.Chunk{ID: "note", ChunkIndex: 3, Content: "manual note", IsEnabled: true}
	require.NoError(t, note.SetDocumentMetadata(&types.DocumentChunkMetadata{CreatedManually: true}))
	disabled := &types.Chunk{ID: "disabled", ChunkIndex: 4, Content: "do not summarize", IsEnabled: false}
	require.NoError(t, disabled.SetDocumentMetadata(&types.DocumentChunkMetadata{CreatedManually: true}))
	chunks := []*types.Chunk{
		note, disabled,
		{
			ID: "second", ChunkIndex: 1, StartAt: 6, EndAt: 36,
			Content: "overlapping parsed content end", IsEnabled: true,
		},
		{
			ID: "first", ChunkIndex: 2, StartAt: 0, EndAt: 32,
			Content: "start overlapping parsed content", IsEnabled: true,
		},
	}
	ordered := sortChunksForSummary(chunks)
	require.Equal(t, []string{"first", "second", "note", "disabled"}, chunkResultIDsForSummary(ordered))
	require.Equal(t, "start overlapping parsed content end\n\nmanual note", reconstructSummaryChunks(ordered))
}

func chunkResultIDsForSummary(chunks []*types.Chunk) []string {
	ids := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		ids = append(ids, chunk.ID)
	}
	return ids
}

func TestSortChunksForSummaryUsesStartAtBeforeEdits(t *testing.T) {
	t.Parallel()
	chunks := []*types.Chunk{
		{ID: "later", ChunkIndex: 2, StartAt: 50, Content: "later"},
		{ID: "earlier", ChunkIndex: 1, StartAt: 0, Content: "earlier"},
	}

	sorted := sortChunksForSummary(chunks)

	if len(sorted) != 2 || sorted[0].ID != "earlier" || sorted[1].ID != "later" {
		t.Fatalf("unedited chunks should sort by start offset, got %#v", sorted)
	}
}
