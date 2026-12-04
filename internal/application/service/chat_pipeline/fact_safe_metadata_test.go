package chatpipeline

import (
	"context"
	"math"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestVerifiedFactDedupKeepsDifferentSourceEvidence(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*types.SearchResult)
	}{
		{"image", func(r *types.SearchResult) { r.ImageInfo = `[{"url":"different-image"}]` }},
		{"PDF page", func(r *types.SearchResult) {
			r.SourceLocators = types.SourceLocators{{Type: types.SourceLocatorPDF, Page: 2}}
		}},
		{"Excel row", func(r *types.SearchResult) {
			r.SourceLocators = types.SourceLocators{{
				Type: types.SourceLocatorSheet, Sheet: "Data", RowStart: 5, RowEnd: 5,
			}}
		}},
		{"source revision", func(r *types.SearchResult) {
			r.SourceLocators = types.SourceLocators{{Type: types.SourceLocatorText, SourceHash: "different"}}
		}},
		{"field context", func(r *types.SearchResult) { r.KnowledgeCustomMetadata = "maximum, not minimum" }},
		{"chunk metadata", func(r *types.SearchResult) { r.ChunkMetadata = types.JSON(`{"field":"maximum"}`) }},
		{"invalid ranking", func(r *types.SearchResult) { r.Score = math.NaN() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			long, short := trustedFactPair()
			tc.change(short)
			require.Len(t, removePartialOverlaps(context.Background(), []*types.SearchResult{long, short}), 2)
		})
	}
}

func TestVerifiedFactDedupKeepsStableIdentityAndNestedCitations(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		long, short := trustedFactPair()
		short.SubChunkID = []string{"original-child"}
		results := []*types.SearchResult{long, short}
		if reverse {
			results[0], results[1] = results[1], results[0]
		}
		got := removePartialOverlaps(context.Background(), results)
		require.Len(t, got, 1)
		require.Same(t, long, got[0])
		require.ElementsMatch(t, []string{"short", "original-child"}, got[0].SubChunkID)
	}

	long, _ := trustedFactPair()
	same := *long
	same.ID = "equal-body"
	got := removePartialOverlaps(context.Background(), []*types.SearchResult{long, &same})
	require.Len(t, got, 1)
	require.Equal(t, "long", got[0].ID)
	// The helper cannot invent an identity for anonymous incoming rows.
	require.Len(t, removeDuplicateResults([]*types.SearchResult{{Content: "same"}, {Content: "same"}}), 2)
}
