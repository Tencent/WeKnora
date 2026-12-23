package service

import (
	"context"
	"time"

	"github.com/Tencent/WeKnora/internal/retrieval"
	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

func traceRawPool(ctx context.Context, g *storeGroup, params []types.RetrieveParams,
	phase string, rr *types.RetrieveResult, elapsed time.Duration,
) {
	if !trace.Enabled(ctx) {
		return
	}
	kind := "keyword"
	if rr.RetrieverType == types.VectorRetrieverType {
		kind = "vector"
	}
	if phase != "initial" {
		kind += "_refill"
	}
	stage := trace.Stage{Kind: kind, Output: len(rr.Results), Elapsed: elapsed.Microseconds()}
	if rr.Error != nil {
		stage.Status = "partial"
	}
	for _, p := range params {
		if p.RetrieverType == rr.RetrieverType {
			stage.Limit = p.TopK
			stage.Threshold = trace.Score(p.Threshold)
			break
		}
	}
	trace.Record(ctx, stage, len(rr.Results), func(i int) trace.Node {
		hit := rr.Results[i]
		n := retrieval.IndexNode(hit)
		n.Out = i + 1
		n.Reason = imageHitDropReason(hit, rr.RetrieverType, g)
		return n
	}, func(i, id int) {
		if hit := rr.Results[i]; hit != nil {
			hit.TraceNodeID = id
		}
	})
}

// Collect parents before RRF overwrites scores and chooses one physical row
// for each chunk. A keyword match may point to the same body as a vector hit.
func traceFusion(ctx context.Context, vector, keyword [][]*types.IndexWithScore, out []*types.IndexWithScore) {
	if !trace.Enabled(ctx) {
		return
	}
	parents := make(map[string][]int)
	total := 0
	for _, lists := range [][][]*types.IndexWithScore{vector, keyword} {
		for _, list := range lists {
			total += len(list)
			for _, hit := range list {
				if hit != nil && hit.TraceNodeID != 0 {
					parents[hit.ChunkID] = append(parents[hit.ChunkID], hit.TraceNodeID)
				}
			}
		}
	}
	trace.Record(ctx, trace.Stage{Kind: "fusion", Input: total, Output: len(out)}, len(out),
		func(i int) trace.Node {
			n := retrieval.IndexNode(out[i])
			n.Parents = parents[n.Chunk]
			n.Out = i + 1
			return n
		}, func(i, id int) { out[i].TraceNodeID = id })
}

func traceFAQ(ctx context.Context, original, kept []*types.IndexWithScore) {
	if !trace.Enabled(ctx) {
		return
	}
	rank := make(map[*types.IndexWithScore]int, len(kept))
	for i, c := range kept {
		rank[c] = i + 1
	}
	trace.Record(ctx, trace.Stage{Kind: "faq", Input: len(original), Output: len(kept)}, len(original),
		func(i int) trace.Node {
			n := retrieval.IndexNode(original[i])
			n.In = i + 1
			n.Out = rank[original[i]]
			if n.Out == 0 {
				n.Reason = "negative_question"
			}
			return n
		}, func(i, id int) { original[i].TraceNodeID = id })
}

func traceMaterialized(ctx context.Context, in []*types.IndexWithScore, out []*types.SearchResult,
	reasons map[*types.IndexWithScore]string, limit int,
) {
	if !trace.Enabled(ctx) {
		return
	}
	rank := make(map[string]int, len(out))
	for i, c := range out {
		rank[c.ID] = i + 1
	}
	trace.Record(ctx, trace.Stage{Kind: "materialize", Input: len(in), Output: len(out), Limit: limit}, len(in),
		func(i int) trace.Node {
			n := retrieval.IndexNode(in[i])
			n.In = i + 1
			n.Reason = reasons[in[i]]
			if n.Reason != "" {
				return n
			}
			if n.Out = rank[n.Chunk]; n.Out > 0 {
				row := out[n.Out-1]
				n.Revision = new(row.ContentRevision)
				n.Kind = row.ChunkType
			} else {
				n.Reason = "outside_primary_slots"
			}
			return n
		}, func(i, id int) {
			if p := rank[in[i].ChunkID]; p > 0 && reasons[in[i]] == "" {
				out[p-1].TraceNodeID = id
			}
		})
}
