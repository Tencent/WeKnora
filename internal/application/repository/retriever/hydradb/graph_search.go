package hydradb

import (
	"context"
	"fmt"

	"github.com/Tencent/WeKnora/internal/types"
)

// SearchGraph returns ranked seeds and a one-hop neighbourhood.
// A nil driver is an unconfigured backend. An empty graph is a real miss.
func (r *Repository) SearchGraph(
	ctx context.Context, namespace types.NameSpace, query string,
) (*types.GraphSearchCandidates, error) {
	if r.driver == nil {
		return nil, nil
	}
	if namespace.KnowledgeBase == "" || namespace.Knowledge != "" {
		return nil, fmt.Errorf("graph search requires exactly one knowledge base")
	}
	stored, err := r.scanNamespace(ctx, namespace)
	if err != nil {
		return nil, err
	}
	ranked := filterOrdered(stored, []string{query})
	out := &types.GraphSearchCandidates{Graph: &types.GraphData{}}
	if len(ranked) > types.GraphSearchMaxSeeds {
		out.TruncationReasons = append(out.TruncationReasons, "candidate_seeds")
		ranked = ranked[:types.GraphSearchMaxSeeds]
	}
	graph, truncated, err := r.expand(ctx, namespace, ranked, types.GraphSearchMaxRows)
	if err != nil {
		return nil, err
	}
	if truncated {
		out.TruncationReasons = append(out.TruncationReasons, "candidate_relations")
	}
	out.Graph = clipGraph(graph)
	return out, nil
}

func clipGraph(graph *types.GraphData) *types.GraphData {
	if graph == nil {
		return &types.GraphData{}
	}
	out := &types.GraphData{
		Node:     make([]*types.GraphNode, 0, len(graph.Node)),
		Relation: make([]*types.GraphRelation, 0, len(graph.Relation)),
	}
	for _, node := range graph.Node {
		out.Node = append(out.Node, clipNode(node))
	}
	for _, relation := range graph.Relation {
		if relation == nil {
			continue
		}
		copied := *relation
		copied.Type = clipRunes(relation.Type, graphSearchTypeRunes)
		out.Relation = append(out.Relation, &copied)
	}
	return out
}

func clipNode(node *types.GraphNode) *types.GraphNode {
	if node == nil {
		return nil
	}
	copied := *node
	copied.Name = clipRunes(node.Name, graphSearchNameRunes)
	copied.KnowledgeID = clipRunes(node.KnowledgeID, graphSearchKnowledgeRunes)
	copied.Chunks = clipList(node.Chunks, graphSearchChunkItems, graphSearchChunkRunes)
	copied.Attributes = clipList(node.Attributes, graphSearchAttributeItems, graphSearchAttributeRunes)
	return &copied
}
