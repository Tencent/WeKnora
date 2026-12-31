package neo4j

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Neo4jRepository is a repository for Neo4j
type Neo4jRepository struct {
	driver     neo4j.Driver
	nodePrefix string
}

const (
	// graphSearchMaxSeedNodes bounds how many entities a single graph search
	// expands from. The match is a substring match, so this is the knob that
	// keeps one vague entity name from pulling in the whole graph.
	graphSearchMaxSeedNodes = 200
	// graphSearchMaxRows bounds returned (node, relation) rows as a backstop
	// for hub entities whose neighbourhood alone is huge.
	graphSearchMaxRows = 2000
)

// NewNeo4jRepository creates a new Neo4j repository
func NewNeo4jRepository(driver neo4j.Driver) interfaces.RetrieveGraphRepository {
	return &Neo4jRepository{driver: driver, nodePrefix: "ENTITY"}
}

// _remove_hyphen removes hyphens from a string
func _remove_hyphen(s string) string {
	return strings.ReplaceAll(s, "-", "_")
}

// Labels returns the labels for a namespace
func (n *Neo4jRepository) Labels(namespace types.NameSpace) []string {
	res := make([]string, 0)
	for _, label := range namespace.Labels() {
		// Preserve labels for server UUIDs. Legacy IDs containing
		// underscores cannot reuse those labels, even after normalization.
		if strings.Contains(label, "_") {
			res = append(res, "CUSTOM"+n.nodePrefix+fmt.Sprintf("%x", label))
			continue
		}
		res = append(res, n.nodePrefix+_remove_hyphen(label))
	}
	return res
}

// Label returns the label for a namespace
func (n *Neo4jRepository) Label(namespace types.NameSpace) string {
	labels := n.Labels(namespace)
	return strings.Join(labels, ":")
}

// AddGraph adds a graph to the Neo4j repository
func (n *Neo4jRepository) AddGraph(ctx context.Context, namespace types.NameSpace, graphs []*types.GraphData) error {
	if n.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	if namespace.KnowledgeBase == "" || namespace.Knowledge == "" {
		return fmt.Errorf("graph writes require a knowledge base and document")
	}
	for _, graph := range graphs {
		if err := n.addGraph(ctx, namespace, graph); err != nil {
			return err
		}
	}
	return nil
}

// addGraph adds a graph to the Neo4j repository
func (n *Neo4jRepository) addGraph(ctx context.Context, namespace types.NameSpace, graph *types.GraphData) error {
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	_, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		// Node import query
		node_import_query := `
			UNWIND $data AS row
			WITH row ORDER BY row.name ASC, row.knowledge_id ASC
			MERGE (node:$(row.labels) {name: row.name, kg: row.knowledge_id})
			ON CREATE SET node += row.props
			SET node.chunks = apoc.coll.union(node.chunks, row.chunks)
			RETURN distinct 'done' AS result
		`
		nodeData := []map[string]interface{}{}
		for _, node := range graph.Node {
			if node == nil {
				continue
			}
			nodeData = append(nodeData, map[string]interface{}{
				"name":         node.Name,
				"knowledge_id": namespace.Knowledge,
				"props":        map[string][]string{"attributes": node.Attributes},
				"chunks":       node.Chunks,
				"labels":       n.Labels(namespace),
			})
		}
		// Neo4j serializes merges that touch the same entities. Concurrent
		// chunks receive model output in different orders, so A-then-B and
		// B-then-A transactions can deadlock. Sort by merge identity to use
		// one lock order across all workers.
		sort.Slice(nodeData, func(i, j int) bool {
			return nodeData[i]["name"].(string) < nodeData[j]["name"].(string)
		})

		// Keep driver errors recognizable by ExecuteWrite's bounded retry.
		// Consume also catches failures reported while pulling the result.
		result, err := tx.Run(ctx, node_import_query, map[string]interface{}{"data": nodeData})
		if err != nil {
			return nil, fmt.Errorf("failed to create nodes: %w", err)
		}
		if _, err = result.Consume(ctx); err != nil {
			return nil, fmt.Errorf("failed to create nodes: %w", err)
		}

		// Relationship import query
		rel_import_query := `
			UNWIND $data AS row
			WITH row,
			     CASE WHEN row.source <= row.target THEN row.source ELSE row.target END AS first_name,
			     CASE WHEN row.source <= row.target THEN row.source_labels ELSE row.target_labels END AS first_labels,
			     CASE WHEN row.source <= row.target THEN row.target ELSE row.source END AS second_name,
			     CASE WHEN row.source <= row.target THEN row.target_labels ELSE row.source_labels END AS second_labels
			ORDER BY first_name ASC, second_name ASC, row.type ASC
			MERGE (first_node:$(first_labels) {name: first_name, kg: row.knowledge_id})
			MERGE (second_node:$(second_labels) {name: second_name, kg: row.knowledge_id})
			WITH row, first_name, first_node, second_node,
			     CASE WHEN row.source = first_name THEN first_node ELSE second_node END AS source,
			     CASE WHEN row.target = first_name THEN first_node ELSE second_node END AS target
			MERGE (source)-[rel:$(row.type)]->(target)
			RETURN distinct 'done'
		`
		relData := []map[string]interface{}{}
		for _, rel := range graph.Relation {
			if rel == nil {
				continue
			}
			relData = append(relData, map[string]interface{}{
				"source":        rel.Node1,
				"target":        rel.Node2,
				"knowledge_id":  namespace.Knowledge,
				"type":          rel.Type,
				"source_labels": n.Labels(namespace),
				"target_labels": n.Labels(namespace),
			})
		}
		// The relationship statement locks source then target before merging
		// the edge. Sort the full identity tuple so every worker sees the same
		// endpoint and edge lock order regardless of model output order.
		sortRelationRowsForLockOrder(relData)

		result, err = tx.Run(ctx, rel_import_query, map[string]interface{}{"data": relData})
		if err != nil {
			return nil, fmt.Errorf("failed to create relationships: %w", err)
		}
		if _, err = result.Consume(ctx); err != nil {
			return nil, fmt.Errorf("failed to create relationships: %w", err)
		}
		return nil, nil
	})
	if err != nil {
		logger.Errorf(ctx, "failed to add graph: %v", err)
		return err
	}
	return nil
}

// sortRelationRowsForLockOrder orders rows by the endpoint pair the Cypher
// statement actually locks. The Go sort keeps the payload deterministic for
// tests and drivers; ORDER BY in the statement is what guarantees execution
// order after UNWIND.
func sortRelationRowsForLockOrder(rows []map[string]interface{}) {
	sort.Slice(rows, func(i, j int) bool {
		leftFirst, leftSecond := canonicalRelationEndpoints(rows[i])
		rightFirst, rightSecond := canonicalRelationEndpoints(rows[j])
		if leftFirst != rightFirst {
			return leftFirst < rightFirst
		}
		if leftSecond != rightSecond {
			return leftSecond < rightSecond
		}
		leftType, rightType := rows[i]["type"].(string), rows[j]["type"].(string)
		if leftType != rightType {
			return leftType < rightType
		}
		if rows[i]["source"].(string) != rows[j]["source"].(string) {
			return rows[i]["source"].(string) < rows[j]["source"].(string)
		}
		return rows[i]["target"].(string) < rows[j]["target"].(string)
	})
}

// canonicalRelationEndpoints returns the order in which the relationship
// statement merges the endpoints: lexicographically smaller name first. The
// second endpoint can be larger than the next row's first endpoint, so the
// statement itself must order rows by this canonical pair rather than by the
// model's original source field.
func canonicalRelationEndpoints(row map[string]interface{}) (string, string) {
	source, target := row["source"].(string), row["target"].(string)
	if source <= target {
		return source, target
	}
	return target, source
}

// DelGraph deletes a graph from the Neo4j repository
func (n *Neo4jRepository) DelGraph(ctx context.Context, namespaces []types.NameSpace) error {
	if n.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	// APOC commits individual batches, so validate every scope before the first write.
	for _, ns := range namespaces {
		if ns.KnowledgeBase == "" || ns.Knowledge == "" {
			return fmt.Errorf("graph deletion requires a knowledge base and document")
		}
	}
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeWrite})
	defer session.Close(ctx)

	result, err := session.ExecuteWrite(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		for _, namespace := range namespaces {
			deleteRelsQuery := `
				CALL apoc.periodic.iterate(
					"MATCH (n:$($labels) {kg: $knowledge_id})-[r]-(m:$($labels) {kg: $knowledge_id}) RETURN r",
					"DELETE r",
					{batchSize: 1000, parallel: true, params: {knowledge_id: $knowledge_id, labels: $labels}}
				) YIELD failedBatches, failedOperations, wasTerminated
				RETURN failedBatches, failedOperations, wasTerminated
        	`
			params := map[string]any{"knowledge_id": namespace.Knowledge, "labels": n.Labels(namespace)}
			if err := runGraphDeleteBatches(ctx, tx, deleteRelsQuery, params); err != nil {
				return nil, fmt.Errorf("failed to delete relationships: %w", err)
			}

			deleteNodesQuery := `
				CALL apoc.periodic.iterate(
					"MATCH (n:$($labels) {kg: $knowledge_id}) RETURN n",
					"DELETE n",
					{batchSize: 1000, parallel: true, params: {knowledge_id: $knowledge_id, labels: $labels}}
				) YIELD failedBatches, failedOperations, wasTerminated
				RETURN failedBatches, failedOperations, wasTerminated
        	`
			if err := runGraphDeleteBatches(ctx, tx, deleteNodesQuery, params); err != nil {
				return nil, fmt.Errorf("failed to delete nodes: %w", err)
			}
		}
		return nil, nil
	})
	if err != nil {
		return err
	}
	logger.Infof(ctx, "delete graph result: %v", result)
	return nil
}

func runGraphDeleteBatches(
	ctx context.Context, tx neo4j.ManagedTransaction, query string, params map[string]any,
) error {
	result, err := tx.Run(ctx, query, params)
	if err != nil {
		return err
	}
	// APOC can return a result row even when one of its inner batches failed.
	record, err := result.Single(ctx)
	if err != nil {
		return err
	}
	failedBatches, _ := record.Get("failedBatches")
	failedOperations, _ := record.Get("failedOperations")
	terminated, _ := record.Get("wasTerminated")
	if failedBatches != int64(0) || failedOperations != int64(0) || terminated != false {
		return fmt.Errorf("incomplete APOC deletion (failed batches: %v, failed operations: %v, terminated: %v)",
			failedBatches, failedOperations, terminated)
	}
	return nil
}

// SearchNode searches for nodes in the Neo4j repository.
//
// The result set is bounded twice; graphSearchCypher owns the query, its
// ordering and the parameters, so both caps can be pinned by a unit test
// without a live database.
func (n *Neo4jRepository) SearchNode(
	ctx context.Context,
	namespace types.NameSpace,
	nodes []string,
) (*types.GraphData, error) {
	if n.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil, nil
	}
	if namespace.KnowledgeBase == "" {
		return nil, fmt.Errorf("graph search requires a knowledge base")
	}
	session := n.driver.NewSession(ctx, neo4j.SessionConfig{AccessMode: neo4j.AccessModeRead})
	defer session.Close(ctx)

	result, err := session.ExecuteRead(ctx, func(tx neo4j.ManagedTransaction) (interface{}, error) {
		query, params := graphSearchCypher(n.Labels(namespace), nodes)
		result, err := tx.Run(ctx, query, params)
		if err != nil {
			return nil, fmt.Errorf("failed to run query: %v", err)
		}

		graphData, err := decodeGraphSearchResult(ctx, result)
		if err != nil {
			return nil, err
		}
		// Make truncation visible. A silent cap reads as "the graph has no more
		// matches" when in fact candidates were dropped.
		if len(graphData.Relation) >= graphSearchMaxRows {
			logger.Warnf(ctx,
				"graph search hit the row cap: %d nodes / %d relations returned "+
					"(seed cap %d, row cap %d) — results are truncated; "+
					"narrow the entity or raise graphSearchMaxRows",
				len(graphData.Node), len(graphData.Relation),
				graphSearchMaxSeedNodes, graphSearchMaxRows)
		} else {
			// Debug, not Info: this runs on the retrieval path for every query.
			logger.Debugf(ctx, "graph search: %d nodes / %d relations (seed cap %d, row cap %d)",
				len(graphData.Node), len(graphData.Relation),
				graphSearchMaxSeedNodes, graphSearchMaxRows)
		}
		return graphData, nil
	})
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	return result.(*types.GraphData), nil
}

// decodeGraphSearchResult keeps document instances distinct and restores the
// stored direction even when the seed is the target of an undirected match.
func decodeGraphSearchResult(ctx context.Context, result neo4j.Result) (*types.GraphData, error) {
	graph := &types.GraphData{}
	nodeSeen := make(map[string]*types.GraphNode)
	relationSeen := make(map[string]bool)
	for result.Next(ctx) {
		record := result.Record()
		if record == nil {
			return nil, fmt.Errorf("graph query returned a nil record")
		}
		n, _, err := neo4j.GetRecordValue[neo4j.Node](record, "n")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph seed: %w", err)
		}
		m, _, err := neo4j.GetRecordValue[neo4j.Node](record, "m")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph neighbour: %w", err)
		}
		r, _, err := neo4j.GetRecordValue[neo4j.Relationship](record, "r")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph relationship: %w", err)
		}
		// Keep the matched seed first for evidence ranking, independently of direction.
		for _, node := range []neo4j.Node{n, m} {
			if nodeSeen[node.ElementId] != nil {
				continue
			}
			decoded, err := decodeGraphNode(node)
			if err != nil {
				return nil, err
			}
			nodeSeen[node.ElementId] = decoded
			graph.Node = append(graph.Node, decoded)
		}
		source, target := n, m
		if r.StartElementId == m.ElementId && r.EndElementId == n.ElementId {
			source, target = m, n
		} else if r.StartElementId != n.ElementId || r.EndElementId != m.ElementId {
			return nil, fmt.Errorf("graph relationship %q does not connect its returned endpoints", r.ElementId)
		}
		if r.ElementId == "" {
			return nil, fmt.Errorf("graph relationship has no element identity")
		}
		if !relationSeen[r.ElementId] {
			relationSeen[r.ElementId] = true
			graph.Relation = append(graph.Relation, &types.GraphRelation{
				Node1: nodeSeen[source.ElementId].Name, Node2: nodeSeen[target.ElementId].Name, Type: r.Type,
				ID: r.ElementId, SourceID: source.ElementId, TargetID: target.ElementId,
			})
		}
	}
	if err := result.Err(); err != nil {
		return nil, fmt.Errorf("failed to read graph query results: %w", err)
	}
	return graph, nil
}

func decodeGraphNode(node neo4j.Node) (*types.GraphNode, error) {
	name, ok := node.Props["name"].(string)
	if node.ElementId == "" || !ok || name == "" {
		return nil, fmt.Errorf("graph node %q has no identity or name", node.ElementId)
	}
	chunks, ok := node.Props["chunks"].([]any)
	if !ok && node.Props["chunks"] != nil {
		return nil, fmt.Errorf("graph node %q has invalid chunks", node.ElementId)
	}
	attributes, ok := node.Props["attributes"].([]any)
	if !ok && node.Props["attributes"] != nil {
		return nil, fmt.Errorf("graph node %q has invalid attributes", node.ElementId)
	}
	knowledgeID, _ := node.Props["kg"].(string)
	return &types.GraphNode{
		Name: name, Chunks: listI2listS(chunks), Attributes: listI2listS(attributes),
		ID: node.ElementId, KnowledgeID: knowledgeID,
	}, nil
}

// graphSearchCypher builds the bounded graph-search query and its parameters
// for one label expression and one set of entity names.
//
// The WHERE clause is a substring match, so a short entity name (or one that is
// a component of many others) matches a large slice of the graph: without a
// bound this returned 1309 nodes / 1917 relations for a single query, which
// then exceeded the reranker's per-request limit and made chunk_merge walk the
// entire set. Three rules keep the caps from deciding the result by accident:
//
//   - Only entities that have at least one relationship can seed an expansion —
//     a relation-less match occupies one of the seed slots and then contributes
//     nothing.
//   - Exact name matches rank first, then the shortest names, then alphabetical
//     order. Ordering by name alone lets an entity whose name *is* the query
//     fall outside the cap once the substring matches exceed it.
//   - The seed order is carried into the row LIMIT, so a truncated result keeps the
//     neighbourhoods of the highest-ranked seeds rather than an arbitrary
//     subset of the rows.
//
// Each edge is expanded only from its earliest seed, so duplicate endpoint
// matches cannot consume the row cap. Only the bounded seed list is collected;
// grouping every candidate relationship would require unbounded working memory.
func graphSearchCypher(labels, nodes []string) (string, map[string]interface{}) {
	query := `
		MATCH (n:$($labels))
		WHERE ANY(nodeText IN $nodes WHERE n.name CONTAINS nodeText)
		  AND EXISTS { (n)--() }
		WITH n,
		     CASE WHEN n.name IN $nodes THEN 0 ELSE 1 END AS seed_rank,
		     size(n.name) AS name_len,
		     n.name AS name
		ORDER BY seed_rank, name_len, name, n.kg, elementId(n)
		LIMIT $maxSeedNodes
		WITH collect(n) AS seeds
		UNWIND range(0, size(seeds) - 1) AS seed_index
		WITH seeds[seed_index] AS n, seeds[0..seed_index] AS earlier_seeds, seed_index
		MATCH (n)-[r]-(m:$($labels))
		WHERE NOT m IN earlier_seeds
		WITH n, r, m, seed_index
		ORDER BY seed_index, elementId(r)
		LIMIT $maxRows
		RETURN n, r, m
	`
	params := map[string]interface{}{
		"labels":       labels,
		"nodes":        nodes,
		"maxSeedNodes": graphSearchMaxSeedNodes,
		"maxRows":      graphSearchMaxRows,
	}
	return query, params
}

func listI2listS(list []any) []string {
	result := make([]string, len(list))
	for i, v := range list {
		result[i] = fmt.Sprintf("%v", v)
	}
	return result
}
