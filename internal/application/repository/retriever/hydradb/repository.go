// Package hydradb stores GraphRAG entities in HydraDB.
//
// HydraDB speaks Bolt and a subset of openCypher. It has no APOC and no Bolt
// transactions, so every statement is an auto-commit session.Run. Node ids are
// caller-supplied integers. Chunk lists are merged in this process and written
// back as JSON strings, because list properties and map addition are rejected.
package hydradb

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// errEmptyNamespace refuses a match that would otherwise touch every entity.
var errEmptyNamespace = errors.New("graph namespace is empty")

// Repository is the HydraDB GraphRAG store for one graph id.
type Repository struct {
	driver neo4j.Driver
	graph  string
}

// NewHydraDBRepository implements entity build, delete, and retrieval.
func NewHydraDBRepository(driver neo4j.Driver) interfaces.RetrieveGraphRepository {
	return newRepository(driver)
}

// NewGraphSearchRepository implements the bounded public graph query.
func NewGraphSearchRepository(driver neo4j.Driver) interfaces.GraphSearchRepository {
	return newRepository(driver)
}

func newRepository(driver neo4j.Driver) *Repository {
	graph := strings.TrimSpace(os.Getenv("HYDRADB_GRAPH"))
	if graph == "" {
		graph = "default"
	}
	return &Repository{driver: driver, graph: graph}
}

type nodeWrite struct {
	id         int64
	name       string
	chunks     []string
	attributes []string
}

type edgeWrite struct {
	src, dst int64
	kinds    []string
}

// AddGraph upserts entities and directed RELATED edges. A second call with the
// same names merges chunk ids and semantic types instead of duplicating rows.
func (r *Repository) AddGraph(ctx context.Context, namespace types.NameSpace, graphs []*types.GraphData) error {
	if r.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	for _, graph := range graphs {
		if err := r.addGraph(ctx, namespace, graph); err != nil {
			logger.Errorf(ctx, "failed to add hydradb graph: %v", err)
			return err
		}
	}
	return nil
}

func (r *Repository) addGraph(ctx context.Context, namespace types.NameSpace, graph *types.GraphData) error {
	if graph == nil {
		return nil
	}
	nodes := map[int64]*nodeWrite{}
	var nodeOrder []int64
	addNode := func(name string, chunks, attributes []string) {
		if name == "" {
			return
		}
		id := nodeID(namespace, name)
		row, ok := nodes[id]
		if !ok {
			row = &nodeWrite{id: id, name: name}
			nodes[id] = row
			nodeOrder = append(nodeOrder, id)
		}
		row.chunks = mergeLists(row.chunks, chunks)
		row.attributes = mergeLists(row.attributes, attributes)
	}
	for _, node := range graph.Node {
		if node == nil {
			continue
		}
		addNode(node.Name, node.Chunks, node.Attributes)
	}
	edges := map[[2]int64]*edgeWrite{}
	var edgeOrder [][2]int64
	for _, relation := range graph.Relation {
		if relation == nil || relation.Node1 == "" || relation.Node2 == "" || relation.Type == "" {
			continue
		}
		addNode(relation.Node1, nil, nil)
		addNode(relation.Node2, nil, nil)
		src := nodeID(namespace, relation.Node1)
		dst := nodeID(namespace, relation.Node2)
		key := [2]int64{src, dst}
		row, ok := edges[key]
		if !ok {
			row = &edgeWrite{src: src, dst: dst}
			edges[key] = row
			edgeOrder = append(edgeOrder, key)
		}
		row.kinds = mergeLists(row.kinds, []string{relation.Type})
	}

	sort.Slice(nodeOrder, func(i, j int) bool { return nodeOrder[i] < nodeOrder[j] })
	nodeRows := make([]map[string]any, 0, len(nodeOrder))
	for _, id := range nodeOrder {
		row := nodes[id]
		existing, found, err := r.readNode(ctx, id)
		if err != nil {
			return err
		}
		chunks := row.chunks
		attributes := row.attributes
		if found {
			chunks = mergeLists(existing.chunks, row.chunks)
			attributes = existing.attributes
		}
		nodeRows = append(nodeRows, map[string]any{
			"id":         id,
			"name":       row.name,
			"kb":         namespace.KnowledgeBase,
			"kg":         namespace.Knowledge,
			"chunks":     encodeList(chunks),
			"attributes": encodeList(attributes),
		})
	}
	if err := r.writeBatches(ctx, nodeUpsertCypher(), "rows", nodeRows); err != nil {
		return fmt.Errorf("create hydradb nodes: %w", err)
	}

	sort.Slice(edgeOrder, func(i, j int) bool {
		if edgeOrder[i][0] != edgeOrder[j][0] {
			return edgeOrder[i][0] < edgeOrder[j][0]
		}
		return edgeOrder[i][1] < edgeOrder[j][1]
	})
	edgeRows := make([]map[string]any, 0, len(edgeOrder))
	for _, key := range edgeOrder {
		row := edges[key]
		rel := relationshipID(row.src, row.dst)
		existing, err := r.readKinds(ctx, row.src, row.dst, rel)
		if err != nil {
			return err
		}
		kinds := mergeLists(existing, row.kinds)
		if len(kinds) == 0 {
			continue
		}
		edgeRows = append(edgeRows, map[string]any{
			"src":   row.src,
			"dst":   row.dst,
			"rel":   rel,
			"kinds": encodeList(kinds),
		})
	}
	if err := r.writeBatches(ctx, edgeUpsertCypher(), "rows", edgeRows); err != nil {
		return fmt.Errorf("create hydradb relationships: %w", err)
	}
	return nil
}

type existingNode struct {
	chunks     []string
	attributes []string
}

func (r *Repository) readNode(ctx context.Context, id int64) (existingNode, bool, error) {
	rows, err := r.run(ctx, readNodeCypher(), map[string]any{"id": id})
	if err != nil {
		return existingNode{}, false, err
	}
	if len(rows) == 0 {
		return existingNode{}, false, nil
	}
	chunks, err := decodeList(rows[0]["chunks"])
	if err != nil {
		return existingNode{}, false, err
	}
	attributes, err := decodeList(rows[0]["attributes"])
	if err != nil {
		return existingNode{}, false, err
	}
	return existingNode{chunks: chunks, attributes: attributes}, true, nil
}

func (r *Repository) readKinds(ctx context.Context, src, dst, rel int64) ([]string, error) {
	rows, err := r.run(ctx, readKindsCypher(), map[string]any{"src": src, "dst": dst, "rel": rel})
	if err != nil {
		return nil, err
	}
	kinds := []string{}
	for _, row := range rows {
		part, err := decodeList(row["kinds"])
		if err != nil {
			return nil, err
		}
		kinds = mergeLists(kinds, part)
	}
	return kinds, nil
}

// DelGraph removes each namespace in its own series of auto-commit batches.
func (r *Repository) DelGraph(ctx context.Context, namespaces []types.NameSpace) error {
	if r.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil
	}
	for _, namespace := range namespaces {
		if err := r.deleteNamespace(ctx, namespace); err != nil {
			return err
		}
	}
	return nil
}

func (r *Repository) deleteNamespace(ctx context.Context, namespace types.NameSpace) error {
	where, params, err := namespaceParams(namespace)
	if err != nil {
		return err
	}
	query := idScanCypher(where)
	var previous int64 = -1
	for {
		rows, err := r.run(ctx, query, params)
		if err != nil {
			return fmt.Errorf("list hydradb nodes: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			id, err := asInt64(row["id"])
			if err != nil {
				return fmt.Errorf("hydradb node id: %w", err)
			}
			ids = append(ids, id)
		}
		if ids[0] == previous {
			return fmt.Errorf("hydradb delete made no progress at id %d", ids[0])
		}
		previous = ids[0]
		payload := make([]map[string]any, len(ids))
		for i, id := range ids {
			payload[i] = map[string]any{"vertex": id}
		}
		if _, err := r.run(ctx, deleteNodesCypher(), map[string]any{"ids": payload}); err != nil {
			return fmt.Errorf("delete hydradb nodes: %w", err)
		}
	}
}

// SearchNode finds name substrings in the namespace and expands one hop.
// Names are filtered in process: HydraDB rejects CONTAINS and IN.
func (r *Repository) SearchNode(
	ctx context.Context, namespace types.NameSpace, nodes []string,
) (*types.GraphData, error) {
	if r.driver == nil {
		logger.Warnf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil, nil
	}
	if len(nodes) == 0 {
		return &types.GraphData{}, nil
	}
	stored, err := r.scanNamespace(ctx, namespace)
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	ranked := filterOrdered(stored, nodes)
	seeds := make([]storedNode, 0, searchNodeMaxSeeds)
	for _, node := range ranked {
		if len(seeds) == searchNodeMaxSeeds {
			break
		}
		connected, err := r.hasRelationship(ctx, node.id)
		if err != nil {
			logger.Errorf(ctx, "search node failed: %v", err)
			return nil, err
		}
		if !connected {
			continue
		}
		seeds = append(seeds, node)
	}
	graph, truncated, err := r.expand(ctx, namespace, seeds, searchNodeMaxRows)
	if err != nil {
		logger.Errorf(ctx, "search node failed: %v", err)
		return nil, err
	}
	if truncated {
		logger.Warnf(ctx,
			"hydradb graph search hit the row cap: %d relations (seed cap %d, row cap %d)",
			len(graph.Relation), searchNodeMaxSeeds, searchNodeMaxRows)
	}
	return graph, nil
}

func (r *Repository) hasRelationship(ctx context.Context, id int64) (bool, error) {
	params := map[string]any{"id": id}
	outgoing, err := r.count(ctx, outgoingDegreeCypher(), params)
	if err != nil || outgoing > 0 {
		return outgoing > 0, err
	}
	incoming, err := r.count(ctx, incomingDegreeCypher(), params)
	if err != nil {
		return false, err
	}
	return incoming > 0, nil
}

func (r *Repository) scanNamespace(ctx context.Context, namespace types.NameSpace) ([]storedNode, error) {
	where, params, err := namespaceParams(namespace)
	if err != nil {
		return nil, err
	}
	var (
		all    []storedNode
		after  int64
		paged  bool
		lastID int64 = -1
	)
	for {
		queryParams := map[string]any{}
		for key, value := range params {
			queryParams[key] = value
		}
		if paged {
			queryParams["after"] = after
		}
		rows, err := r.run(ctx, scanCypher(where, paged), queryParams)
		if err != nil {
			return nil, err
		}
		if len(rows) == 0 {
			return all, nil
		}
		for _, row := range rows {
			node, err := decodeStored(row)
			if err != nil {
				return nil, err
			}
			if node.id <= lastID {
				return nil, fmt.Errorf("hydradb namespace scan did not advance past id %d", lastID)
			}
			all = append(all, node)
			lastID = node.id
		}
		if len(rows) < hydradbBatchSize {
			return all, nil
		}
		after = lastID
		paged = true
	}
}

func decodeStored(row map[string]any) (storedNode, error) {
	id, err := asInt64(row["id"])
	if err != nil {
		return storedNode{}, fmt.Errorf("graph node id: %w", err)
	}
	name := asString(row["name"])
	if name == "" {
		return storedNode{}, fmt.Errorf("graph node %d has no name", id)
	}
	chunks, err := decodeList(row["chunks"])
	if err != nil {
		return storedNode{}, err
	}
	attributes, err := decodeList(row["attributes"])
	if err != nil {
		return storedNode{}, err
	}
	return storedNode{
		id: id, name: name, kb: asString(row["kb"]), kg: asString(row["kg"]),
		chunks: chunks, attributes: attributes,
	}, nil
}

type pendingRelation struct {
	other     storedNode
	otherID   int64
	kind      string
	outgoing  bool
	source    int64
	target    int64
	sourceRef storedNode
	targetRef storedNode
}

func (r *Repository) expand(
	ctx context.Context, namespace types.NameSpace, seeds []storedNode, maxRows int,
) (*types.GraphData, bool, error) {
	graph := &types.GraphData{}
	seenNodes := map[int64]bool{}
	seedIndex := map[int64]int{}
	for i, seed := range seeds {
		seedIndex[seed.id] = i
		if seenNodes[seed.id] {
			continue
		}
		seenNodes[seed.id] = true
		graph.Node = append(graph.Node, seed.toGraphNode())
	}
	seenRelations := map[string]bool{}
	truncated := false
	for index, seed := range seeds {
		outgoing, err := r.neighbourEdges(ctx, seed, true)
		if err != nil {
			return nil, false, err
		}
		incoming, err := r.neighbourEdges(ctx, seed, false)
		if err != nil {
			return nil, false, err
		}
		pending := append(outgoing, incoming...)
		sort.Slice(pending, func(i, j int) bool {
			if pending[i].otherID != pending[j].otherID {
				return pending[i].otherID < pending[j].otherID
			}
			if pending[i].outgoing != pending[j].outgoing {
				return pending[i].outgoing
			}
			return pending[i].kind < pending[j].kind
		})
		for _, relation := range pending {
			if !relation.other.inNamespace(namespace) && relation.other.id != seed.id {
				continue
			}
			if earlier, ok := seedIndex[relation.otherID]; ok && earlier < index {
				continue
			}
			identity := relationIdentity(relation.source, relation.target, relation.kind)
			if seenRelations[identity] {
				continue
			}
			if len(graph.Relation) == maxRows {
				truncated = true
				return graph, truncated, nil
			}
			if !seenNodes[relation.other.id] {
				seenNodes[relation.other.id] = true
				graph.Node = append(graph.Node, relation.other.toGraphNode())
			}
			seenRelations[identity] = true
			graph.Relation = append(graph.Relation, &types.GraphRelation{
				Node1:    relation.sourceRef.name,
				Node2:    relation.targetRef.name,
				Type:     relation.kind,
				ID:       identity,
				SourceID: relation.sourceRef.toGraphNode().ID,
				TargetID: relation.targetRef.toGraphNode().ID,
			})
		}
	}
	return graph, truncated, nil
}

func (r *Repository) neighbourEdges(ctx context.Context, seed storedNode, outgoing bool) ([]pendingRelation, error) {
	query := incomingCypher()
	if outgoing {
		query = outgoingCypher()
	}
	rows, err := r.run(ctx, query, map[string]any{"id": seed.id})
	if err != nil {
		return nil, err
	}
	out := make([]pendingRelation, 0, len(rows))
	for _, row := range rows {
		other, err := decodeStored(row)
		if err != nil {
			return nil, err
		}
		kinds, err := decodeList(row["kinds"])
		if err != nil {
			return nil, err
		}
		for _, kind := range kinds {
			if kind == "" {
				continue
			}
			item := pendingRelation{other: other, otherID: other.id, kind: kind, outgoing: outgoing}
			if outgoing {
				item.source, item.target = seed.id, other.id
				item.sourceRef, item.targetRef = seed, other
			} else {
				item.source, item.target = other.id, seed.id
				item.sourceRef, item.targetRef = other, seed
			}
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *Repository) countNamespace(ctx context.Context, namespace types.NameSpace) (int64, int64, int64, error) {
	where, params, err := namespaceParams(namespace)
	if err != nil {
		return 0, 0, 0, err
	}
	nodes, err := r.count(ctx, countNodesCypher(where), params)
	if err != nil {
		return 0, 0, 0, err
	}
	outgoing, err := r.count(ctx, countOutgoingCypher(where), params)
	if err != nil {
		return 0, 0, 0, err
	}
	incoming, err := r.count(ctx, countIncomingCypher(where), params)
	if err != nil {
		return 0, 0, 0, err
	}
	return nodes, outgoing, incoming, nil
}

func (r *Repository) count(ctx context.Context, query string, params map[string]any) (int64, error) {
	rows, err := r.run(ctx, query, params)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	return asInt64(rows[0]["c"])
}

func namespaceParams(namespace types.NameSpace) (string, map[string]any, error) {
	where, err := namespaceWhere(namespace.KnowledgeBase != "", namespace.Knowledge != "")
	if err != nil {
		return "", nil, err
	}
	params := map[string]any{}
	if namespace.KnowledgeBase != "" {
		params["kb"] = namespace.KnowledgeBase
	}
	if namespace.Knowledge != "" {
		params["kg"] = namespace.Knowledge
	}
	return where, params, nil
}

func (r *Repository) writeBatches(ctx context.Context, query, param string, rows []map[string]any) error {
	for _, batch := range splitBatches(rows, hydradbBatchSize) {
		if _, err := r.run(ctx, query, map[string]any{param: batch}); err != nil {
			return err
		}
	}
	return nil
}

// run executes one auto-commit statement. HydraDB rejects explicit transactions.
func (r *Repository) run(ctx context.Context, query string, params map[string]any) ([]map[string]any, error) {
	if r.driver == nil {
		return nil, fmt.Errorf("hydradb driver is nil")
	}
	session := r.driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: r.graph})
	defer func() {
		if err := session.Close(ctx); err != nil {
			logger.Warnf(ctx, "Failed to close HydraDB session: %v", err)
		}
	}()
	result, err := session.Run(ctx, query, params)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0)
	for result.Next(ctx) {
		record := result.Record()
		if record == nil {
			return nil, fmt.Errorf("hydradb query returned a nil record")
		}
		copied := make(map[string]any, len(record.Keys))
		for key, value := range record.AsMap() {
			copied[key] = value
		}
		rows = append(rows, copied)
	}
	if err := result.Err(); err != nil {
		return nil, err
	}
	if _, err := result.Consume(ctx); err != nil {
		return nil, err
	}
	return rows, nil
}
