package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestTraceFusionPreservesBothRawScores(t *testing.T) {
	ctx, r := trace.Start(context.Background(), nil, true, true)
	ctx = trace.Begin(ctx, "quick", "")
	vector := &types.IndexWithScore{ChunkID: "same", Score: .82}
	keyword := &types.IndexWithScore{ChunkID: "same", Score: 8.4}
	for i, h := range []*types.IndexWithScore{vector, keyword} {
		rr := &types.RetrieveResult{Results: []*types.IndexWithScore{h}, RetrieverType: types.VectorRetrieverType}
		if i == 1 {
			rr.RetrieverType = types.KeywordsRetrieverType
		}
		traceRawPool(ctx, &storeGroup{}, nil, "initial", rr, 0)
	}
	out := fuseOrDeduplicate(ctx, [][]*types.IndexWithScore{{vector}}, [][]*types.IndexWithScore{{keyword}}, nil)
	require.Len(t, out, 1)
	s, ok := r.Seal()
	require.True(t, ok)
	stages := s.Calls[0].Stages
	require.Len(t, stages, 3)
	require.Equal(t, .82, *stages[0].Nodes[0].Score)
	require.Equal(t, 8.4, *stages[1].Nodes[0].Score)
	require.Equal(t, []int{1, 2}, stages[2].Nodes[0].Parents)
	require.Equal(t, stages[2].Nodes[0].ID, out[0].TraceNodeID)
	require.Empty(t, s.Summary().Calls[0].Stages[0].Nodes)
	require.Len(t, s.Calls[0].Stages[0].Nodes, 1)
}

func TestConcurrentFusionOverridesNeverChangeTenant(t *testing.T) {
	base := &types.RetrievalConfig{RRFVectorWeight: .7, RRFKeywordWeight: .3}
	for _, name := range []string{"baseline", "keyword"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			want := "v"
			if name == "keyword" {
				ctx = retrieval.WithFusion(ctx, types.RetrievalConfig{RRFVectorWeight: .1, RRFKeywordWeight: .9})
				want = "k"
			}
			for range 30 {
				out := fuseOrDeduplicate(ctx, [][]*types.IndexWithScore{{{ChunkID: "v"}}},
					[][]*types.IndexWithScore{{{ChunkID: "k"}}}, base)
				require.Equal(t, want, out[0].ChunkID)
				require.Equal(t, .7, base.RRFVectorWeight)
			}
		})
	}
}
