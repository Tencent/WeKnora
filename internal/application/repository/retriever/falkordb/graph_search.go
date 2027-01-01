package falkordb

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// NewGraphSearchRepository constructs the bounded public-query adapter.
func NewGraphSearchRepository(client *falkordb.FalkorDB) interfaces.GraphSearchRepository {
	repo := &FalkorDBRepository{nodePrefix: "ENTITY"}
	if client != nil {
		repo.graph = client.SelectGraph(graphName)
	}
	return repo
}

// Field caps for the public graph search. They used to live in the Neo4j
// Cypher projection; FalkorDB has no map projections, so the bounds moved
// into decodeGraphSearchNode, one rune-aware clip per field.
const (
	graphSearchNameLimit      = 513
	graphSearchKnowledgeLimit = 129
	graphSearchTypeLimit      = 129
	graphSearchChunkListLimit = 513
	graphSearchChunkLimit     = 129
	graphSearchAttrListLimit  = 21
	graphSearchAttributeLimit = 1001
)

// graphSearchLabel quotes every identifier. KB IDs are data, never Cypher,
// including imported/legacy IDs containing punctuation or backticks.
func (f *FalkorDBRepository) graphSearchLabel(namespace types.NameSpace) (string, error) {
	if namespace.KnowledgeBase == "" || namespace.Knowledge != "" {
		return "", fmt.Errorf("graph search requires exactly one knowledge base")
	}
	labels := f.Labels(namespace)
	for i, label := range labels {
		labels[i] = quoteLabel(label)
	}
	return strings.Join(labels, ":"), nil
}

// SearchGraph returns ranked seed entities and a bounded one-hop neighbourhood.
func (f *FalkorDBRepository) SearchGraph(
	ctx context.Context, namespace types.NameSpace, query string,
) (*types.GraphSearchCandidates, error) {
	if f.graph == nil {
		return nil, nil // Distinguished from an available backend with no matches.
	}
	label, err := f.graphSearchLabel(namespace)
	if err != nil {
		return nil, err
	}
	// Bound the server-side runtime of both statements, mirroring the
	// transaction timeout of the Neo4j implementation.
	options := falkordb.NewQueryOptions().SetTimeout(int(types.GraphSearchTimeout / time.Millisecond))

	seeds, truncatedSeeds, err := f.probeGraphSearchSeeds(ctx, label, query, options)
	if err != nil {
		return nil, err
	}
	out := &types.GraphSearchCandidates{Graph: &types.GraphData{}}
	if truncatedSeeds {
		out.TruncationReasons = append(out.TruncationReasons, "candidate_seeds")
	}
	if len(seeds) == 0 {
		return out, nil
	}
	seedIDs := make([]uint64, 0, len(seeds))
	seen := make(map[string]bool, len(seeds))
	for _, node := range seeds {
		seedIDs = append(seedIDs, node.id)
		seen[node.ID] = true
		out.Graph.Node = append(out.Graph.Node, node.GraphNode)
	}

	rows, truncatedRelations, err := f.expandSeedNodes(ctx, label, seedIDs, types.GraphSearchMaxRows+1, options)
	if err != nil {
		return nil, err
	}
	if truncatedRelations || len(rows) > types.GraphSearchMaxRows {
		out.TruncationReasons = append(out.TruncationReasons, "candidate_relations")
	}
	for _, row := range rows {
		for _, node := range []*falkordb.Node{row.n, row.m} {
			decoded, err := decodeGraphSearchNode(node)
			if err != nil {
				return nil, err
			}
			if !seen[decoded.ID] {
				out.Graph.Node = append(out.Graph.Node, decoded)
				seen[decoded.ID] = true
			}
		}
		relation := &types.GraphRelation{
			ID:   strconv.FormatUint(row.r.ID, 10),
			Type: clipRunes(row.r.Relation, graphSearchTypeLimit),
		}
		source, target := row.n, row.m
		if row.r.SourceNodeID() == row.m.ID && row.r.DestNodeID() == row.n.ID {
			source, target = row.m, row.n
		}
		relation.SourceID = strconv.FormatUint(source.ID, 10)
		relation.TargetID = strconv.FormatUint(target.ID, 10)
		if !seen[relation.SourceID] || !seen[relation.TargetID] {
			return nil, fmt.Errorf("graph relationship has an unreturned endpoint")
		}
		out.Graph.Relation = append(out.Graph.Relation, relation)
	}
	return out, nil
}

// probedSeed is a decoded, bounded seed node together with its FalkorDB id.
type probedSeed struct {
	*types.GraphNode
	id uint64
}

// probeGraphSearchSeeds matches seed entities by name substring, ranked exact
// match first, and decodes one node per row with the public field caps. The
// statement fetches one row beyond the cap so truncation stays observable.
func (f *FalkorDBRepository) probeGraphSearchSeeds(
	ctx context.Context, label, query string, options *falkordb.QueryOptions,
) ([]probedSeed, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	statement := `
		MATCH (n:` + label + `)
		WHERE n.name CONTAINS $query
		WITH n ORDER BY CASE WHEN n.name = $query THEN 0 ELSE 1 END,
			size(n.name), n.name, n.kg, id(n)
		LIMIT ` + strconv.Itoa(types.GraphSearchMaxSeeds+1) + `
		RETURN n
	`
	result, err := f.graph.ROQuery(statement, map[string]any{"query": query}, options)
	if err != nil {
		return nil, false, fmt.Errorf("failed to run query: %w", err)
	}
	seeds := []probedSeed{}
	truncated := false
	for result.Next() {
		if len(seeds) == types.GraphSearchMaxSeeds {
			truncated = true
			continue
		}
		node, err := recordNode(result.Record(), "n")
		if err != nil {
			return nil, false, fmt.Errorf("failed to decode graph seed: %w", err)
		}
		decoded, err := decodeGraphSearchNode(node)
		if err != nil {
			return nil, false, err
		}
		seeds = append(seeds, probedSeed{GraphNode: decoded, id: node.ID})
	}
	return seeds, truncated, nil
}

// decodeGraphSearchNode applies the public field caps to one node. Bounds are
// rune-based to match the character semantics of substring().
func decodeGraphSearchNode(node *falkordb.Node) (*types.GraphNode, error) {
	name, ok := node.Properties["name"].(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("graph node %d has no name", node.ID)
	}
	knowledgeID, ok := node.Properties["kg"].(string)
	if !ok || knowledgeID == "" {
		return nil, fmt.Errorf("graph node %d has no knowledge_id", node.ID)
	}
	chunks, ok := node.Properties["chunks"].([]any)
	if !ok && node.Properties["chunks"] != nil {
		return nil, fmt.Errorf("invalid graph node chunks")
	}
	attributes, ok := node.Properties["attributes"].([]any)
	if !ok && node.Properties["attributes"] != nil {
		return nil, fmt.Errorf("invalid graph node attributes")
	}
	return &types.GraphNode{
		ID:          strconv.FormatUint(node.ID, 10),
		Name:        clipRunes(name, graphSearchNameLimit),
		KnowledgeID: clipRunes(knowledgeID, graphSearchKnowledgeLimit),
		Chunks:      clipList(chunks, graphSearchChunkListLimit, graphSearchChunkLimit),
		Attributes:  clipList(attributes, graphSearchAttrListLimit, graphSearchAttributeLimit),
	}, nil
}

// clipRunes keeps at most limit characters, matching substring()'s character
// (not byte) semantics.
func clipRunes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// clipList keeps at most listLimit items and clips every item to itemLimit
// characters.
func clipList(values []any, listLimit, itemLimit int) []string {
	if len(values) > listLimit {
		values = values[:listLimit]
	}
	clipped := make([]string, 0, len(values))
	for _, value := range values {
		text, ok := value.(string)
		if !ok {
			clipped = append(clipped, fmt.Sprintf("%v", value))
			continue
		}
		clipped = append(clipped, clipRunes(text, itemLimit))
	}
	return clipped
}
