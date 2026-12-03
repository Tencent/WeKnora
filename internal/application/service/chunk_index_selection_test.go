package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

// A section shorter than child_chunk_size comes out of the parent-child
// splitter as a single child identical to its parent: no parent row is
// created and ParentIndex stays -1. Such a chunk has no ParentChunkID but is
// still the only copy of that section, so it must be embedded. Regression
// guard for short sections disappearing from vector recall.
func TestCollectIndexableTextChunksKeepsParentlessChildren(t *testing.T) {
	parent := &types.Chunk{ID: "p1", ChunkType: types.ChunkTypeParentText, Content: "section two + three"}
	childWithParent := &types.Chunk{
		ID: "c1", ChunkType: types.ChunkTypeText, ParentChunkID: "p1", Content: "section two",
	}
	shortSection := &types.Chunk{
		ID: "c2", ChunkType: types.ChunkTypeText, ParentChunkID: "", Content: "section one",
	}
	blank := &types.Chunk{ID: "c3", ChunkType: types.ChunkTypeText, ParentChunkID: "", Content: "  \n\t "}

	got := collectIndexableTextChunks([]*types.Chunk{parent, childWithParent, shortSection, blank, nil})

	if len(got) != 2 {
		t.Fatalf("expected 2 indexable chunks, got %d: %+v", len(got), got)
	}
	if got[0].ID != "c1" || got[1].ID != "c2" {
		t.Errorf("unexpected selection: %q, %q", got[0].ID, got[1].ID)
	}
}

// Flat (non parent-child) documents must keep every text chunk indexed.
func TestCollectIndexableTextChunksFlatDocument(t *testing.T) {
	chunks := []*types.Chunk{
		{ID: "a", ChunkType: types.ChunkTypeText, Content: "one"},
		{ID: "b", ChunkType: types.ChunkTypeText, Content: "two"},
		{ID: "img", ChunkType: types.ChunkTypeImageOCR, Content: "ocr text"},
	}
	got := collectIndexableTextChunks(chunks)
	if len(got) != 2 {
		t.Fatalf("expected 2 indexable chunks, got %d", len(got))
	}
	for _, c := range got {
		if c.ChunkType != types.ChunkTypeText {
			t.Errorf("non-text chunk %q selected", c.ID)
		}
	}
}