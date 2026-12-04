package chatpipeline

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestFactDedupPreservesUniqueSpecificationNumbers(t *testing.T) {
	var stem strings.Builder
	for i := range 60 {
		fmt.Fprintf(&stem, "specification%02d ", i)
	}
	results := []*types.SearchResult{
		{ID: "a", Content: stem.String() + "voltage=5V", Score: 0.9},
		{ID: "b", Content: stem.String() + "voltage=12V additional", Score: 0.8},
	}
	require.Len(t, removePartialOverlaps(context.Background(), results), 2,
		"even one unique specification value in a long passage must survive")
}

func TestFactDedupPreservesAssignmentsAndNegation(t *testing.T) {
	for _, tc := range []struct{ name, a, b string }{
		{
			"assignments", "connector alpha supports 5V and connector beta supports 12V",
			"connector alpha supports 12V and connector beta supports 5V",
		},
		{
			"negation", "product module firmware compatibility requires signed images and supports operation",
			"product module firmware compatibility requires signed images and does not support operation",
		},
		{
			"table cells", "| device | input | output |\n| unit-a | 5 | 12 |",
			"| device | input | output |\n| unit-a | 12 | 5 |",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			results := []*types.SearchResult{{ID: "a", Content: tc.a, Score: 0.9}, {ID: "b", Content: tc.b, Score: 0.8}}
			require.Len(t, removePartialOverlaps(context.Background(), results), 2)
		})
	}
}

func TestFactDedupPreservesCaseAndContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b *types.SearchResult
	}{
		{
			"unit case", &types.SearchResult{ID: "a", Content: "Current = 5 mA"},
			&types.SearchResult{ID: "b", Content: "Current = 5 MA"},
		},
		{
			"section meaning", &types.SearchResult{ID: "a", Content: "Voltage = 5V", ContextHeader: "Minimum"},
			&types.SearchResult{ID: "b", Content: "Voltage = 5V", ContextHeader: "Maximum"},
		},
		{
			"code whitespace", &types.SearchResult{ID: "a", Content: "if ready:\n    start()\nstop()"},
			&types.SearchResult{ID: "b", Content: "if ready:\n    start()\n    stop()"},
		},
		{
			"independent source", &types.SearchResult{ID: "a", Content: "Voltage = 5V", KnowledgeID: "spec-v1"},
			&types.SearchResult{ID: "b", Content: "Voltage = 5V", KnowledgeID: "spec-v2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Len(t, removeDuplicateResults([]*types.SearchResult{tc.a, tc.b}), 2)
		})
	}
	// Actual repeated identities still consume only one candidate.
	r := &types.SearchResult{ID: "same", Content: "Voltage = 5V"}
	require.Len(t, removeDuplicateResults([]*types.SearchResult{r, r}), 1)
}

func TestFactDedupHigherScoreDoesNotEraseLongerFacts(t *testing.T) {
	results := []*types.SearchResult{
		{ID: "short", Content: "alpha beta gamma delta", Score: 0.99},
		{ID: "long", Content: "alpha beta gamma delta with mandatory additional test", Score: 0.5},
	}
	require.Len(t, removePartialOverlaps(context.Background(), results), 2,
		"the high-scoring short passage does not contain the longer passage's facts")
}

func trustedFactPair() (*types.SearchResult, *types.SearchResult) {
	long := &types.SearchResult{
		ID: "long", Content: "alpha beta gamma", StartAt: 0, EndAt: 16, Score: 0.9,
		KnowledgeID: "doc", KnowledgeBaseID: "kb", ChunkType: "text", ContextHeader: "Technical data",
	}
	short := *long
	short.ID, short.Content, short.StartAt, short.EndAt, short.Score = "short", "beta", 6, 10, 0.5
	return long, &short
}

func TestFactDedupRequiresSourceProof(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*types.SearchResult)
	}{
		{"other document", func(r *types.SearchResult) { r.KnowledgeID = "other-doc" }},
		{"other KB", func(r *types.SearchResult) { r.KnowledgeBaseID = "other-kb" }},
		{"other section", func(r *types.SearchResult) { r.ContextHeader = "Different meaning" }},
		{"edited", func(r *types.SearchResult) { r.ContentRevision = 1 }},
		{"expanded", func(r *types.SearchResult) { r.ContentRewritten = true }},
		{"stale offsets", func(r *types.SearchResult) { r.StartAt, r.EndAt = 0, 4 }},
		{"other chunk type", func(r *types.SearchResult) { r.ChunkType = "image" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			long, short := trustedFactPair()
			tc.change(short)
			require.Len(t, removePartialOverlaps(context.Background(), []*types.SearchResult{long, short}), 2)
		})
	}
}

func TestFactDedupRetainsOriginalCitationBodies(t *testing.T) {
	long, short := trustedFactPair()
	got := removePartialOverlaps(context.Background(), []*types.SearchResult{long, short})
	require.Len(t, got, 1)
	require.Same(t, long, got[0])
	require.Contains(t, got[0].SubChunkID, short.ID, "existing source hydration must retain the subsumed citation")
	require.Equal(t, "alpha beta gamma", got[0].Content)
	require.Equal(t, "beta", short.Content)
	// A better-scored short result is kept without sacrificing longer evidence.
	long, short = trustedFactPair()
	short.Score = 1
	require.Len(t, removePartialOverlaps(context.Background(), []*types.SearchResult{long, short}), 2)
}
