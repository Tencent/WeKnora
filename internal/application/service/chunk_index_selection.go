package service

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// collectIndexableTextChunks returns the chunks that should be embedded.
//
// Only ChunkTypeText chunks are embeddable: parent chunks (parent_text) exist
// for context expansion and are never vectorised.
//
// A text chunk deliberately does NOT have to carry a ParentChunkID. In
// parent-child mode the splitter keeps a section top-level (ParentIndex = -1,
// no parent row) whenever the section fits in a single child chunk and that
// child is byte-identical to its parent — see chunker.SplitParentChild. Those
// chunks are self-contained and must still be indexed; gating them on
// ParentChunkID != "" silently removed every section shorter than
// child_chunk_size from the vector index, so short sections could only be
// found by keyword search.
func collectIndexableTextChunks(insertChunks []*types.Chunk) []*types.Chunk {
	textChunks := make([]*types.Chunk, 0, len(insertChunks))
	for _, chunk := range insertChunks {
		if chunk == nil || chunk.ChunkType != types.ChunkTypeText {
			continue
		}
		// An all-whitespace chunk has nothing to embed; the caller already
		// skips empty content, this keeps the helper safe on its own.
		if strings.TrimSpace(chunk.Content) == "" {
			continue
		}
		textChunks = append(textChunks, chunk)
	}
	return textChunks
}