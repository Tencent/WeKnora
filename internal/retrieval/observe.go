package retrieval

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

// ObserveScope records the resolved, authorized scope. In particular a partial
// lookup or a tool's optional KB filter can't make a mixed scope shareable.
func ObserveScope(ctx context.Context, targets types.SearchTargets, policy any) {
	if !trace.Enabled(ctx) {
		return
	}
	tenant := types.CallerFromContext(ctx).TenantID
	id := ""
	for _, t := range targets {
		if t == nil || t.TenantID == 0 || t.TenantID != tenant || t.KnowledgeBaseID == "" ||
			(id != "" && id != t.KnowledgeBaseID) {
			id = ""
			break
		}
		id = t.KnowledgeBaseID
	}
	trace.Scope(ctx, id, targets, policy)
}

// Parent returns a previous stage link only for recorded nodes.
func Parent(id int) []int {
	if id > 0 {
		return []int{id}
	}
	return nil
}

// IndexNode projects a raw index hit into the text-free trace format.
func IndexNode(h *types.IndexWithScore) trace.Node {
	if h == nil {
		return trace.Node{}
	}
	return trace.Node{
		Evidence: trace.Evidence{KB: h.KnowledgeBaseID, Document: h.KnowledgeID, Chunk: h.ChunkID},
		Score:    trace.Score(h.Score), Parents: Parent(h.TraceNodeID),
	}
}

// ResultNode projects a materialized hit into the text-free trace format.
func ResultNode(h *types.SearchResult) trace.Node {
	if h == nil {
		return trace.Node{}
	}
	return trace.Node{
		Evidence: trace.Evidence{
			KB: h.KnowledgeBaseID, Document: h.KnowledgeID, Chunk: h.ID,
			Revision: new(h.ContentRevision), Kind: h.ChunkType,
		},
		Score: trace.Score(h.Score), Parents: Parent(h.TraceNodeID),
	}
}

// Cut follows an actual filtering decision. Inputs can be reordered, but
// output objects must be a subset of the original pointers.
func Cut(ctx context.Context, kind, reason string, before, after []*types.SearchResult, limit int) {
	if !trace.Enabled(ctx) {
		return
	}
	rank := make(map[*types.SearchResult]int, len(after))
	for i, r := range after {
		rank[r] = i + 1
	}
	trace.Record(ctx, trace.Stage{Kind: kind, Input: len(before), Output: len(after), Limit: limit},
		len(before), func(i int) trace.Node {
			n := ResultNode(before[i])
			n.In = i + 1
			n.Out = rank[before[i]]
			if n.Out == 0 {
				n.Reason = reason
			}
			return n
		}, func(i, id int) {
			if r := before[i]; r != nil && rank[r] > 0 {
				r.TraceNodeID = id
			}
		})
}

// Rows records a materialized list. Keep a separate snapshot before changing
// scores, replacing parents, or sorting in place.
func Rows(ctx context.Context, kind string, rows []*types.SearchResult) {
	RowsWithStatus(ctx, kind, "ok", rows)
}

// RowsWithStatus keeps partial hits and the status of their producing branch together.
func RowsWithStatus(ctx context.Context, kind, status string, rows []*types.SearchResult) {
	if !trace.Enabled(ctx) {
		return
	}
	trace.Record(ctx, trace.Stage{Kind: kind, Status: status, Input: len(rows), Output: len(rows)}, len(rows),
		func(i int) trace.Node { n := ResultNode(rows[i]); n.Out = i + 1; return n },
		func(i, id int) {
			if rows[i] != nil {
				rows[i].TraceNodeID = id
			}
		})
}

// Inputs retains pre-merge identities for linking consolidated results.
type Inputs struct {
	nodes []trace.Node
	count int
}

// Capture saves the input identities before in-place merging.
func Capture(ctx context.Context, rows []*types.SearchResult) Inputs {
	input := Inputs{count: len(rows)}
	if !trace.Detail(ctx) {
		return input
	}
	for _, row := range rows[:min(len(rows), 500)] {
		if row != nil {
			input.nodes = append(input.nodes, ResultNode(row))
		}
	}
	return input
}

// Merge maps the evidence IDs attached by the actual merge to every output.
// Never infer a lost or kept citation from text similarity.
func (in Inputs) Merge(ctx context.Context, rows []*types.SearchResult) {
	if !trace.Enabled(ctx) {
		return
	}
	parents := make(map[string][]int)
	for _, n := range in.nodes {
		parents[n.Chunk] = append(parents[n.Chunk], n.Parents...)
	}
	trace.Record(ctx, trace.Stage{
		Kind: "merge", Input: in.count, Output: len(rows),
		Truncated: trace.Detail(ctx) && len(in.nodes) < in.count,
	}, len(rows), func(i int) trace.Node {
		row := rows[i]
		n := ResultNode(row)
		n.Out = i + 1
		if row == nil {
			return n
		}
		add := func(chunk string) {
			for _, parent := range parents[chunk] {
				if !slices.Contains(n.Parents, parent) {
					n.Parents = append(n.Parents, parent)
				}
			}
		}
		add(row.ID)
		for _, id := range row.SubChunkID {
			add(id)
		}
		for _, s := range row.CitationSources {
			if s != nil {
				add(s.ID)
			}
		}
		if len(n.Parents) > 1 {
			n.Reason = "merged_into"
		}
		if len(n.Parents) == 0 {
			n.Reason = "expanded_source"
		}
		return n
	}, func(i, id int) {
		if rows[i] != nil {
			rows[i].TraceNodeID = id
		}
	})
}

type fusionKey struct{}

// WithFusion binds one immutable copy to this experiment, including any FAQ
// refill calls. It is not a request DTO or a change to TenantInfo.
func WithFusion(ctx context.Context, cfg types.RetrievalConfig) context.Context {
	return context.WithValue(ctx, fusionKey{}, cfg)
}

// Fusion returns isolated experiment settings or the production fallback.
func Fusion(ctx context.Context, fallback *types.RetrievalConfig) *types.RetrievalConfig {
	if cfg, ok := ctx.Value(fusionKey{}).(types.RetrievalConfig); ok {
		return &cfg
	}
	return fallback
}
