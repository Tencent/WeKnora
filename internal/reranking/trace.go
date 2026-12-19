package reranking

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// Use the same input positions as candidate pruning, the model and MMR.
// Duplicate chunks from different branches must not steal one another's score.
func traceSelection(ctx context.Context, input []*types.SearchResult, res *Result, opts Options,
	candidates, sorted []int, elapsed time.Duration,
) {
	if !trace.Enabled(ctx) {
		return
	}
	stage := trace.Stage{
		Kind: "rerank_select", Input: len(input), Output: len(res.Results),
		Limit: opts.TopK, Threshold: trace.Score(res.Diagnostics.EffectiveThreshold),
		Status: string(res.Diagnostics.Outcome), Elapsed: elapsed.Microseconds(),
	}
	if res.Diagnostics.Outcome == types.RerankOutcomeModelError {
		stage.Status = "degraded"
	}
	if !trace.Detail(ctx) {
		trace.Record(ctx, stage, 0, nil, nil)
		return
	}
	scored := make(map[int]*float64, len(candidates))
	for _, i := range candidates {
		scored[i] = nil
	}
	for _, score := range res.ModelScores {
		scored[candidates[score.Index]] = trace.Score(score.RelevanceScore)
	}
	ranking := make(map[int]int, len(sorted))
	for rank, i := range sorted {
		ranking[i] = rank + 1
	}
	returned := make(map[int]int, len(res.Indices))
	for rank, i := range res.Indices {
		returned[i] = rank + 1
	}
	trace.Record(ctx, stage, len(input), func(i int) trace.Node {
		n := retrieval.ResultNode(input[i])
		n.In = ranking[i]
		n.Out = returned[i]
		v, candidate := scored[i]
		n.Model = v
		if n.In > 0 {
			n.Score = trace.Score(res.Scored[n.In-1].Score)
		}
		switch {
		case stage.Status == "degraded":
			n.Reason = "model_error_fallback"
		case n.Out > 0:
			if row := res.Results[n.Out-1]; row != nil &&
				row.Metadata[types.MetadataKeptBy] == types.KeptByImageVector {
				n.Reason = "image_vector_fallback"
			}
		case !candidate:
			n.Reason = "candidate_cap_or_empty"
		case v == nil:
			n.Reason = "not_scored"
		case n.In == 0:
			n.Reason = "rerank_rejected"
		default:
			n.Reason = "mmr_not_selected"
		}
		return n
	}, func(i, id int) {
		if j := returned[i]; j > 0 && res.Results[j-1] != nil {
			res.Results[j-1].TraceNodeID = id
		}
	})
}
