// Package falkordb implements the knowledge graph storage and query adapters
// on top of FalkorDB. FalkorDB executes every GRAPH.QUERY atomically and
// serially per graph, so the managed transactions and APOC procedures of the
// Neo4j implementation map here to plain openCypher upserts whose identities
// make re-running an extraction repair a partially applied batch.
package falkordb

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/FalkorDB/falkordb-go/v2"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// graphName is the single FalkorDB graph every namespace writes into. Tenant
// and knowledge isolation uses per-namespace labels, mirroring the Neo4j
// mapping, so one graph key keeps every retrieval query label-filtered.
const graphName = "weknora"

// graphQuerier is the query surface of *falkordb.Graph the repository depends
// on; tests substitute it to inspect statements without a live database.
type graphQuerier interface {
	Query(query string, params map[string]interface{}, options *falkordb.QueryOptions) (*falkordb.QueryResult, error)
	ROQuery(query string, params map[string]interface{}, options *falkordb.QueryOptions) (*falkordb.QueryResult, error)
}

// FalkorDBRepository is a repository for FalkorDB
type FalkorDBRepository struct {
	graph      graphQuerier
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

// NewFalkorDBRepository creates a new FalkorDB repository. A nil client keeps
// the disabled mode observable: every method logs NOT SUPPORT RETRIEVE GRAPH
// and returns, exactly like the Neo4j adapter with a nil driver.
func NewFalkorDBRepository(client *falkordb.FalkorDB) interfaces.RetrieveGraphRepository {
	repo := &FalkorDBRepository{nodePrefix: "ENTITY"}
	if client != nil {
		repo.graph = client.SelectGraph(graphName)
	}
	return repo
}

// _remove_hyphen removes hyphens from a string
func _remove_hyphen(s string) string {
	return strings.ReplaceAll(s, "-", "_")
}

// Labels returns the labels for a namespace
func (f *FalkorDBRepository) Labels(namespace types.NameSpace) []string {
	res := make([]string, 0)
	for _, label := range namespace.Labels() {
		res = append(res, f.nodePrefix+_remove_hyphen(label))
	}
	return res
}

// Label returns the label for a namespace
func (f *FalkorDBRepository) Label(namespace types.NameSpace) string {
	labels := f.Labels(namespace)
	return strings.Join(labels, ":")
}

// quoteLabel backtick-quotes one identifier so labels and relationship types
// interpolated into a statement stay data, never Cypher, including imported
// or legacy values containing punctuation or backticks. FalkorDB follows the
// openCypher escaping rule: a backtick inside is doubled.
func quoteLabel(label string) string {
	return "`" + strings.ReplaceAll(label, "`", "``") + "`"
}

// labelExpr quotes every label of the namespace into a multi-label pattern.
func (f *FalkorDBRepository) labelExpr(namespace types.NameSpace) string {
	labels := f.Labels(namespace)
	quoted := make([]string, len(labels))
	for i, label := range labels {
		quoted[i] = quoteLabel(label)
	}
	return strings.Join(quoted, ":")
}

// AddGraph adds a graph to the FalkorDB repository
func (f *FalkorDBRepository) AddGraph(ctx context.Context, namespace types.NameSpace, graphs []*types.GraphData) error {
	if f.graph == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	for _, graph := range graphs {
		if err := f.addGraph(ctx, namespace, graph); err != nil {
			return err
		}
	}
	return nil
}

// addGraph upserts the extracted entities first and the relationships after,
// so relationship endpoints merged by the second statement are already final.
// Each statement runs atomically; concurrent chunks extract in different
// orders, but FalkorDB serializes queries per graph, so the deterministic row
// ordering below only keeps writes reproducible — there is no lock order to
// maintain.
func (f *FalkorDBRepository) addGraph(ctx context.Context, namespace types.NameSpace, graph *types.GraphData) error {
	if err := f.addGraphNodes(namespace, graph); err != nil {
		return err
	}
	return f.addGraphRelationships(ctx, namespace, graph)
}

// addGraphNodes merges every entity on (labels, name, knowledge) and unions
// the new chunk references into the stored list. The apoc.merge.node +
// apoc.coll.union calls of the Neo4j statement become a MERGE with ON CREATE
// / ON MATCH SET and a filtered list concatenation.
func (f *FalkorDBRepository) addGraphNodes(namespace types.NameSpace, graph *types.GraphData) error {
	nodeData := []map[string]interface{}{}
	for _, node := range graph.Node {
		if node == nil {
			continue
		}
		attributes := node.Attributes
		if attributes == nil {
			attributes = []string{}
		}
		chunks := node.Chunks
		if chunks == nil {
			chunks = []string{}
		}
		nodeData = append(nodeData, map[string]interface{}{
			"name":         node.Name,
			"knowledge_id": namespace.Knowledge,
			"attributes":   attributes,
			"chunks":       chunks,
		})
	}
	if len(nodeData) == 0 {
		return nil
	}
	// Deterministic row order keeps the write payload stable for tests and
	// logs regardless of the model's output order.
	sort.Slice(nodeData, func(i, j int) bool {
		return nodeData[i]["name"].(string) < nodeData[j]["name"].(string)
	})
	query := `
		UNWIND $data AS row
		MERGE (n:` + f.labelExpr(namespace) + ` {name: row.name, kg: row.knowledge_id})
		ON CREATE SET n.attributes = row.attributes, n.chunks = row.chunks
		ON MATCH SET n.chunks = n.chunks + [chunk IN row.chunks WHERE NOT chunk IN n.chunks]
	`
	if _, err := f.graph.Query(query, paramsList(nodeData), nil); err != nil {
		return fmt.Errorf("failed to create nodes: %w", err)
	}
	return nil
}

// paramsList packs typed rows into the []interface{} of maps the client's
// parameter serializer understands; []map[string]interface{} would panic in
// its ToString switch.
func paramsList(rows []map[string]interface{}) map[string]interface{} {
	data := make([]interface{}, len(rows))
	for i, row := range rows {
		data[i] = row
	}
	return map[string]interface{}{"data": data}
}

// addGraphRelationships merges endpoints and edges. A Cypher relationship
// type cannot be a parameter, so rows are grouped per type and the type is
// backtick-quoted into the statement; the grouping also keeps one statement
// per type instead of one UNWIND row fan-out per type mix.
func (f *FalkorDBRepository) addGraphRelationships(
	ctx context.Context, namespace types.NameSpace, graph *types.GraphData,
) error {
	relData := []map[string]interface{}{}
	for _, rel := range graph.Relation {
		if rel == nil {
			continue
		}
		if rel.Type == "" {
			logger.Warnf(ctx, "skipping graph relation without a type: %s -> %s", rel.Node1, rel.Node2)
			continue
		}
		relData = append(relData, map[string]interface{}{
			"source":       rel.Node1,
			"target":       rel.Node2,
			"knowledge_id": namespace.Knowledge,
			"type":         rel.Type,
		})
	}
	if len(relData) == 0 {
		return nil
	}
	sortRelationRows(relData)
	rowsByType := make(map[string][]map[string]interface{})
	for _, row := range relData {
		rowsByType[row["type"].(string)] = append(rowsByType[row["type"].(string)], row)
	}
	relTypes := make([]string, 0, len(rowsByType))
	for relType := range rowsByType {
		relTypes = append(relTypes, relType)
	}
	sort.Strings(relTypes)
	labelExpr := f.labelExpr(namespace)
	for _, relType := range relTypes {
		query := `
			UNWIND $data AS row
			MERGE (a:` + labelExpr + ` {name: row.source, kg: row.knowledge_id})
			MERGE (b:` + labelExpr + ` {name: row.target, kg: row.knowledge_id})
			MERGE (a)-[r:` + quoteLabel(relType) + `]->(b)
		`
		if _, err := f.graph.Query(query, paramsList(rowsByType[relType]), nil); err != nil {
			return fmt.Errorf("failed to create relationships: %w", err)
		}
	}
	return nil
}

// sortRelationRows orders rows by their canonical endpoint pair and type so
// every write is reproducible regardless of the model's output order.
func sortRelationRows(rows []map[string]interface{}) {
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

// canonicalRelationEndpoints returns the endpoint pair in lexicographical
// order, mirroring the identity the original statement merged on.
func canonicalRelationEndpoints(row map[string]interface{}) (string, string) {
	source, target := row["source"].(string), row["target"].(string)
	if source <= target {
		return source, target
	}
	return target, source
}

// DelGraph deletes a graph from the FalkorDB repository. FalkorDB deletes a
// node's relationships together with the node, so the Neo4j implementation's
// batched APOC deletion collapses to one DETACH DELETE statement.
func (f *FalkorDBRepository) DelGraph(ctx context.Context, namespaces []types.NameSpace) error {
	if f.graph == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	for _, namespace := range namespaces {
		query := `
			MATCH (n:` + f.labelExpr(namespace) + ` {kg: $knowledge_id})
			DETACH DELETE n
		`
		params := map[string]any{"knowledge_id": namespace.Knowledge}
		if _, err := f.graph.Query(query, params, nil); err != nil {
			return fmt.Errorf("failed to delete graph: %w", err)
		}
	}
	return nil
}

// SearchNode searches for nodes in the FalkorDB repository.
//
// The result set is bounded twice; the seed query and the per-seed expansion
// own their ordering and limits, so both caps can be pinned by unit tests
// without a live database.
func (f *FalkorDBRepository) SearchNode(
	ctx context.Context,
	namespace types.NameSpace,
	nodes []string,
) (*types.GraphData, error) {
	if f.graph == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil, nil
	}
	label := f.labelExpr(namespace)

	seedIDs, err := f.selectSeedNodes(ctx, label, nodes)
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	// The internal retrieval path runs unbounded server-side, mirroring the
	// Neo4j implementation whose SearchNode transaction had no timeout either.
	rows, truncated, err := f.expandSeedNodes(ctx, label, seedIDs, graphSearchMaxRows, nil)
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	graphData, err := decodeGraphSearchResult(rows)
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	// Make truncation visible. A silent cap reads as "the graph has no more
	// matches" when in fact candidates were dropped.
	if truncated || len(graphData.Relation) >= graphSearchMaxRows {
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
}

// seedQuery builds the bounded seed-selection statement and its parameters
// for one label expression and one set of entity names.
//
// The WHERE clause is a substring match, so a short entity name (or one that
// is a component of many others) matches a large slice of the graph: without
// a bound this returned 1309 nodes / 1917 relations for a single query, which
// then exceeded the reranker's per-request limit and made chunk_merge walk the
// entire set. Three rules keep the caps from deciding the result by accident:
//
//   - Only entities that have at least one relationship can seed an expansion —
//     a relation-less match occupies one of the seed slots and then contributes
//     nothing.
//   - Exact name matches rank first, then the shortest names, then alphabetical
//     order. Ordering by name alone lets an entity whose name *is* the query
//     fall outside the cap once the substring matches exceed it.
//   - FalkorDB has no elementId(); id() is the equivalent node identity, and
//     ids are already unique, stable tie breakers for same-named instances.
func (f *FalkorDBRepository) seedQuery(labelExpr string, nodes []string) (string, map[string]interface{}) {
	query := `
		MATCH (n:` + labelExpr + `)-[x]-(y)
		WHERE ANY(nodeText IN $nodes WHERE n.name CONTAINS nodeText)
		WITH DISTINCT n,
		     CASE WHEN n.name IN $nodes THEN 0 ELSE 1 END AS seed_rank,
		     size(n.name) AS name_len, n.name AS name, n.kg AS kg, id(n) AS nid
		ORDER BY seed_rank, name_len, name, kg, nid
		LIMIT ` + strconv.Itoa(graphSearchMaxSeedNodes) + `
		RETURN n
	`
	return query, map[string]interface{}{"nodes": nodes}
}

// selectSeedNodes returns the ids of the ranked seed entities.
func (f *FalkorDBRepository) selectSeedNodes(ctx context.Context, labelExpr string, nodes []string) ([]uint64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	query, params := f.seedQuery(labelExpr, nodes)
	result, err := f.graph.ROQuery(query, params, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to run query: %w", err)
	}
	seedIDs := make([]uint64, 0, graphSearchMaxSeedNodes)
	for result.Next() {
		node, err := recordNode(result.Record(), "n")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph seed: %w", err)
		}
		seedIDs = append(seedIDs, node.ID)
	}
	return seedIDs, nil
}

// expandSeedNodes expands the bounded one-hop neighbourhood of every seed in
// rank order. The expansion runs one bounded query per seed: FalkorDB has no
// existential subqueries or list slicing in patterns, and per-seed queries
// bound both the rows materialized per statement and the total row budget,
// while expanding each edge from its earliest seed only.
func (f *FalkorDBRepository) expandSeedNodes(
	ctx context.Context, labelExpr string, seedIDs []uint64, maxRows int, options *falkordb.QueryOptions,
) ([]graphSearchRow, bool, error) {
	return expandSeedRows(ctx, func(ctx context.Context, seedID uint64, limit int) ([]graphSearchRow, error) {
		return f.expandOneSeed(ctx, labelExpr, seedID, limit, options)
	}, seedIDs, maxRows)
}

// seedRowFetcher returns up to limit one-hop rows of one seed.
type seedRowFetcher func(ctx context.Context, seedID uint64, limit int) ([]graphSearchRow, error)

// expandSeedRows keeps the ranked seed order, drops rows whose neighbour was
// already expanded as an earlier seed, and stops at maxRows rows.
func expandSeedRows(
	ctx context.Context, fetch seedRowFetcher, seedIDs []uint64, maxRows int,
) ([]graphSearchRow, bool, error) {
	rows := make([]graphSearchRow, 0, maxRows)
	// Seeds already expanded never re-emit an edge: an edge between two seeds
	// is returned once, from the earlier one.
	prior := make(map[uint64]bool, len(seedIDs))
	truncated := false
	for _, seedID := range seedIDs {
		if err := ctx.Err(); err != nil {
			return rows, truncated, err
		}
		if len(rows) >= maxRows {
			truncated = true
			break
		}
		seedRows, err := fetch(ctx, seedID, maxRows-len(rows))
		if err != nil {
			return rows, truncated, err
		}
		for _, row := range seedRows {
			if prior[row.m.ID] {
				continue
			}
			if len(rows) == maxRows {
				truncated = true
				break
			}
			rows = append(rows, row)
		}
		prior[seedID] = true
	}
	return rows, truncated, nil
}

// expandOneSeed returns up to limit (seed, relationship, neighbour) rows of
// one seed's one-hop neighbourhood, in id(r) order. The seed id is passed as
// an int64 parameter: the client's parameter serializer rejects uint64.
func (f *FalkorDBRepository) expandOneSeed(
	ctx context.Context, labelExpr string, seedID uint64, limit int, options *falkordb.QueryOptions,
) ([]graphSearchRow, error) {
	query := `
		MATCH (n:` + labelExpr + `)-[r]-(m:` + labelExpr + `)
		WHERE id(n) = $seedId
		WITH n, r, m ORDER BY id(r)
		LIMIT ` + strconv.Itoa(limit) + `
		RETURN n, r, m
	`
	result, err := f.graph.ROQuery(query, map[string]interface{}{"seedId": int64(seedID)}, options)
	if err != nil {
		return nil, fmt.Errorf("failed to run query: %w", err)
	}
	rows := []graphSearchRow{}
	for result.Next() {
		record := result.Record()
		n, err := recordNode(record, "n")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph seed: %w", err)
		}
		m, err := recordNode(record, "m")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph neighbour: %w", err)
		}
		r, err := recordEdge(record, "r")
		if err != nil {
			return nil, fmt.Errorf("failed to decode graph relationship: %w", err)
		}
		rows = append(rows, graphSearchRow{n: n, r: r, m: m})
	}
	return rows, nil
}

// graphSearchRow is one (seed, relationship, neighbour) result row.
type graphSearchRow struct {
	n *falkordb.Node
	r *falkordb.Edge
	m *falkordb.Node
}

// recordNode reads a node value from a query record.
func recordNode(record *falkordb.Record, key string) (*falkordb.Node, error) {
	if record == nil {
		return nil, fmt.Errorf("graph query returned a nil record")
	}
	value, ok := record.Get(key)
	if !ok {
		return nil, fmt.Errorf("graph record has no %s value", key)
	}
	node, isNode := value.(*falkordb.Node)
	if !isNode || node == nil {
		return nil, fmt.Errorf("graph record value %s is not a node", key)
	}
	return node, nil
}

// recordEdge reads a relationship value from a query record.
func recordEdge(record *falkordb.Record, key string) (*falkordb.Edge, error) {
	if record == nil {
		return nil, fmt.Errorf("graph query returned a nil record")
	}
	value, ok := record.Get(key)
	if !ok {
		return nil, fmt.Errorf("graph record has no %s value", key)
	}
	edge, isEdge := value.(*falkordb.Edge)
	if !isEdge || edge == nil {
		return nil, fmt.Errorf("graph record value %s is not a relationship", key)
	}
	return edge, nil
}

// decodeGraphSearchResult keeps document instances distinct and restores the
// stored direction even when the seed is the target of an undirected match.
func decodeGraphSearchResult(rows []graphSearchRow) (*types.GraphData, error) {
	graph := &types.GraphData{}
	nodeSeen := make(map[uint64]*types.GraphNode)
	relationSeen := make(map[uint64]bool)
	for _, row := range rows {
		if row.n == nil || row.m == nil || row.r == nil {
			return nil, fmt.Errorf("graph query returned an incomplete record")
		}
		// Keep the matched seed first for evidence ranking, independently of direction.
		for _, node := range []*falkordb.Node{row.n, row.m} {
			if nodeSeen[node.ID] != nil {
				continue
			}
			decoded, err := decodeGraphNode(node)
			if err != nil {
				return nil, err
			}
			nodeSeen[node.ID] = decoded
			graph.Node = append(graph.Node, decoded)
		}
		source, target := row.n, row.m
		if row.r.SourceNodeID() == row.m.ID && row.r.DestNodeID() == row.n.ID {
			source, target = row.m, row.n
		} else if row.r.SourceNodeID() != row.n.ID || row.r.DestNodeID() != row.m.ID {
			// FalkorDB relationship ids are unique from 0, so every parsed
			// relationship carries identity; a mismatched endpoint pair is a
			// decode bug, not missing identity.
			return nil, fmt.Errorf("graph relationship %d does not connect its returned endpoints", row.r.ID)
		}
		if !relationSeen[row.r.ID] {
			relationSeen[row.r.ID] = true
			graph.Relation = append(graph.Relation, &types.GraphRelation{
				Node1: nodeSeen[source.ID].Name, Node2: nodeSeen[target.ID].Name, Type: row.r.Relation,
				ID:       strconv.FormatUint(row.r.ID, 10),
				SourceID: strconv.FormatUint(source.ID, 10),
				TargetID: strconv.FormatUint(target.ID, 10),
			})
		}
	}
	return graph, nil
}

func decodeGraphNode(node *falkordb.Node) (*types.GraphNode, error) {
	name, ok := node.Properties["name"].(string)
	if !ok || name == "" {
		return nil, fmt.Errorf("graph node %d has no name", node.ID)
	}
	chunks, ok := node.Properties["chunks"].([]any)
	if !ok && node.Properties["chunks"] != nil {
		return nil, fmt.Errorf("graph node %d has invalid chunks", node.ID)
	}
	attributes, ok := node.Properties["attributes"].([]any)
	if !ok && node.Properties["attributes"] != nil {
		return nil, fmt.Errorf("graph node %d has invalid attributes", node.ID)
	}
	knowledgeID, _ := node.Properties["kg"].(string)
	return &types.GraphNode{
		Name: name, Chunks: listI2listS(chunks), Attributes: listI2listS(attributes),
		ID: strconv.FormatUint(node.ID, 10), KnowledgeID: knowledgeID,
	}, nil
}

func listI2listS(list []any) []string {
	result := make([]string, len(list))
	for i, v := range list {
		result[i] = fmt.Sprintf("%v", v)
	}
	return result
}
