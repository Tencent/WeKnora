package service

import (
	"strings"

	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
)

func isManuallyCreatedChunk(chunk *types.Chunk) bool {
	meta, err := chunk.DocumentMetadata()
	return err == nil && meta != nil && meta.CreatedManually
}

// Manual additions have no source offsets. Reconstruct the parsed body using
// its existing overlap rules, then append enabled notes in their chunk order.
func reconstructSummaryChunks(sortedChunks []*types.Chunk) string {
	parsed := make([]*types.Chunk, 0, len(sortedChunks))
	notes := make([]string, 0)
	edited := false
	for _, chunk := range sortedChunks {
		if isManuallyCreatedChunk(chunk) {
			if chunk.IsEnabled && strings.TrimSpace(chunk.Content) != "" {
				notes = append(notes, chunk.Content)
			}
			continue
		}
		parsed = append(parsed, chunk)
		edited = edited || chunk.ContentRevision > 0
	}
	var body string
	if edited {
		parts := make([]string, 0, len(parsed))
		for _, chunk := range parsed {
			if chunk.IsEnabled && strings.TrimSpace(chunk.Content) != "" {
				parts = append(parts, chunk.Content)
			}
		}
		body = strings.Join(parts, "\n\n")
	} else {
		body = searchutil.MergeTextChunks(parsed, "")
	}
	if body != "" {
		notes = append([]string{body}, notes...)
	}
	return strings.Join(notes, "\n\n")
}
