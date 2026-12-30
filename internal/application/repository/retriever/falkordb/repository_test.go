package falkordb

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// stubQuerier records statements without a live database. Read results are a
// statistics-only reply, so Next() iterates zero records; populated rows are
// tested through the decode helpers on fabricated nodes and edges.
type stubQuerier struct {
	queries []string
	params  []map[string]interface{}
	options []*falkordb.QueryOptions
	ro      []bool
	// failOn is the 1-based statement index that returns failErr.
	failOn  int
	failErr error
}

func (s *stubQuerier) record(
	query string, params map[string]interface{}, options *falkordb.QueryOptions, readOnly bool,
) (*falkordb.QueryResult, error) {
	index := len(s.queries) + 1
	s.queries = append(s.queries, query)
	s.params = append(s.params, params)
	s.options = append(s.options, options)
	s.ro = append(s.ro, readOnly)
	if s.failOn == index {
		return nil, s.failErr
	}
	// Statistics-only reply shape: one statistics array, no result rows.
	return falkordb.QueryResultNew(nil, []interface{}{[]interface{}{"Nodes created: 0"}})
}

func (s *stubQuerier) Query(
	query string, params map[string]interface{}, options *falkordb.QueryOptions,
) (*falkordb.QueryResult, error) {
	return s.record(query, params, options, false)
}

func (s *stubQuerier) ROQuery(
	query string, params map[string]interface{}, options *falkordb.QueryOptions,
) (*falkordb.QueryResult, error) {
	return s.record(query, params, options, true)
}

// TestSeedQueryBoundsAndOrders pins the seed-selection rules: relation-less
// entities are excluded before the cap, exact name matches outrank substring
// hits, and same-named instances get stable id tie breakers.
func TestSeedQueryBoundsAndOrders(t *testing.T) {
	repo := &FalkorDBRepository{nodePrefix: "ENTITY"}
	query, params := repo.seedQuery("`ENTITY_kb`", []string{"安恒"})

	for _, want := range []string{
		"MATCH (n:`ENTITY_kb`)-[x]-(y)",
		"ANY(nodeText IN $nodes WHERE n.name CONTAINS nodeText)",
		"CASE WHEN n.name IN $nodes THEN 0 ELSE 1 END AS seed_rank",
		"ORDER BY seed_rank, name_len, name, kg, nid",
		"LIMIT 200",
	} {
		if !strings.Contains(query, want) {
			t.Errorf("query is missing %q:\n%s", want, query)
		}
	}
	// The relationship existence check must sit in the first pattern, before
	// the seed cap: a relation-less match would waste one of the seed slots.
	relAt := strings.Index(query, ")-[x]-(y)")
	seedCapAt := strings.Index(query, "LIMIT 200")
	if relAt < 0 || seedCapAt < 0 || relAt > seedCapAt {
		t.Errorf("the relationship check must precede the seed cap:\n%s", query)
	}
	if got, ok := params["nodes"].([]string); !ok || len(got) != 1 || got[0] != "安恒" {
		t.Errorf("nodes param = %#v, want []string{\"安恒\"}", params["nodes"])
	}
}

// TestExpandOneSeedQueryShape pins the per-seed expansion statement: identity
// match on the FalkorDB id, deterministic edge order, and the caller-owned
// remaining row budget as the LIMIT.
func TestExpandOneSeedQueryShape(t *testing.T) {
	stub := &stubQuerier{}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	_, err := repo.expandOneSeed(context.Background(), "`ENTITY_kb`", 7, 42, nil)
	require.NoError(t, err)
	require.Len(t, stub.queries, 1)
	assert.True(t, stub.ro[0])
	assert.Contains(t, stub.queries[0], "MATCH (n:`ENTITY_kb`)-[r]-(m:`ENTITY_kb`)")
	assert.Contains(t, stub.queries[0], "WHERE id(n) = $seedId")
	assert.Contains(t, stub.queries[0], "ORDER BY id(r)")
	assert.Contains(t, stub.queries[0], "LIMIT 42")
	require.NotNil(t, stub.params[0]["seedId"])
	// The client's parameter serializer panics on uint64; ids must be int64.
	assert.IsType(t, int64(0), stub.params[0]["seedId"])
	assert.EqualValues(t, 7, stub.params[0]["seedId"])
}

func graphTestNode(id uint64, name, document, chunk string, attributes ...string) *falkordb.Node {
	attrs := make([]interface{}, len(attributes))
	for i, attribute := range attributes {
		attrs[i] = attribute
	}
	node := falkordb.NodeNew(nil, "", map[string]interface{}{
		"name": name, "kg": document, "chunks": []interface{}{chunk}, "attributes": attrs,
	})
	node.ID = id
	return node
}

func graphTestEdge(id uint64, relType string, source, target *falkordb.Node) *falkordb.Edge {
	edge := falkordb.EdgeNew(relType, source, target, nil)
	edge.ID = id
	return edge
}

func graphTestRow(n, m *falkordb.Node, r *falkordb.Edge) graphSearchRow {
	return graphSearchRow{n: n, r: r, m: m}
}

func TestDecodeGraphSearchDirectionAndIdentity(t *testing.T) {
	a := graphTestNode(1, "Acme", "doc1", "c1")
	b := graphTestNode(2, "Shanghai", "doc1", "c1")
	r := graphTestEdge(10, "LOCATED_IN", a, b)
	reverse := graphTestEdge(11, "LOCATED_IN", b, a)
	self := graphTestEdge(12, "RELATED_TO", a, a)
	for _, tt := range []struct {
		name      string
		rows      []graphSearchRow
		nodeCount int
		firstNode string
		relations [][3]string
	}{
		{"outgoing", []graphSearchRow{graphTestRow(a, b, r)}, 2, "1", [][3]string{{"10", "1", "2"}}},
		{"incoming", []graphSearchRow{graphTestRow(b, a, r)}, 2, "2", [][3]string{{"10", "1", "2"}}},
		{
			"both seeds",
			[]graphSearchRow{graphTestRow(b, a, r), graphTestRow(a, b, r)},
			2, "2",
			[][3]string{{"10", "1", "2"}},
		},
		{
			"bidirectional",
			[]graphSearchRow{graphTestRow(a, b, r), graphTestRow(a, b, reverse)},
			2, "1",
			[][3]string{{"10", "1", "2"}, {"11", "2", "1"}},
		},
		{
			"self loop",
			[]graphSearchRow{graphTestRow(a, a, self), graphTestRow(a, a, self)},
			1, "1",
			[][3]string{{"12", "1", "1"}},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			graph, err := decodeGraphSearchResult(tt.rows)
			require.NoError(t, err)
			require.Len(t, graph.Node, tt.nodeCount)
			assert.Equal(t, tt.firstNode, graph.Node[0].ID, "seed evidence priority must not change")
			require.Len(t, graph.Relation, len(tt.relations))
			for i, want := range tt.relations {
				got := graph.Relation[i]
				assert.Equal(t, want, [3]string{got.ID, got.SourceID, got.TargetID})
				byID := map[string]string{"1": "Acme", "2": "Shanghai"}
				assert.Equal(t, byID[want[1]], got.Node1)
				assert.Equal(t, byID[want[2]], got.Node2)
			}
		})
	}
}

func TestDecodeGraphSearchPreservesSameNamedDocumentSources(t *testing.T) {
	a1 := graphTestNode(1, "Acme", "doc1", "c1", "doc1 attribute")
	b1 := graphTestNode(2, "Shanghai", "doc1", "c1")
	a2 := graphTestNode(3, "Acme", "doc2", "c2", "doc2 attribute")
	b2 := graphTestNode(4, "Shanghai", "doc2", "c2")
	r1 := graphTestEdge(10, "LOCATED_IN", a1, b1)
	r2 := graphTestEdge(11, "LOCATED_IN", a2, b2)
	for _, rows := range [][]graphSearchRow{
		{graphTestRow(b1, a1, r1), graphTestRow(b2, a2, r2), graphTestRow(a1, b1, r1)},
		{graphTestRow(b2, a2, r2), graphTestRow(b1, a1, r1), graphTestRow(a2, b2, r2)},
	} {
		graph, err := decodeGraphSearchResult(rows)
		require.NoError(t, err)
		require.Len(t, graph.Node, 4)
		require.Len(t, graph.Relation, 2, "same names and type do not make two document edges identical")
		var sources, attributes []string
		for _, node := range graph.Node {
			if node.Name == "Acme" {
				sources = append(sources, node.KnowledgeID+":"+node.Chunks[0])
				attributes = append(attributes, node.Attributes...)
			}
		}
		assert.ElementsMatch(t, []string{"doc1:c1", "doc2:c2"}, sources)
		assert.ElementsMatch(t, []string{"doc1 attribute", "doc2 attribute"}, attributes)
	}
}

func TestDecodeGraphSearchReportsInvalidRecords(t *testing.T) {
	a := graphTestNode(1, "Acme", "doc", "c")
	b := graphTestNode(2, "Shanghai", "doc", "c")
	r := graphTestEdge(10, "LOCATED_IN", a, b)
	for _, rows := range [][]graphSearchRow{
		{{}},
		{graphTestRow(nil, b, r)},
		{graphTestRow(a, nil, r)},
		{graphTestRow(a, b, nil)},
		{graphTestRow(falkordb.NodeNew(nil, "", map[string]interface{}{}), b, r)},
		{graphTestRow(a, b, graphTestEdge(10, "LOCATED_IN", a, graphTestNode(3, "Elsewhere", "doc", "c")))},
	} {
		graph, err := decodeGraphSearchResult(rows)
		assert.Error(t, err)
		assert.Nil(t, graph)
	}

	// Optional properties may be absent in legacy graph data.
	legacy := graphTestNode(5, "Acme", "doc", "c")
	delete(legacy.Properties, "attributes")
	delete(legacy.Properties, "chunks")
	legacyEdge := graphTestEdge(10, "LOCATED_IN", legacy, b)
	graph, err := decodeGraphSearchResult([]graphSearchRow{graphTestRow(legacy, b, legacyEdge)})
	require.NoError(t, err)
	assert.Empty(t, graph.Node[0].Attributes)
	assert.Empty(t, graph.Node[0].Chunks)
}

// TestExpandSeedRowsDeduplicatesAndBoundsRows covers the ranked per-seed
// expansion: edges between two seeds are kept once (from the earlier seed),
// the row budget bounds total rows, and overflow is reported as truncation.
func TestExpandSeedRowsDeduplicatesAndBoundsRows(t *testing.T) {
	a := graphTestNode(1, "Acme", "doc1", "c1")
	b := graphTestNode(2, "Shanghai", "doc1", "c1")
	c := graphTestNode(3, "Wuhan", "doc1", "c1")
	ab := graphTestEdge(10, "NEAR", a, b)
	ac := graphTestEdge(11, "NEAR", a, c)
	bc := graphTestEdge(12, "NEAR", b, c)

	t.Run("edge between two seeds kept once", func(t *testing.T) {
		var requested []uint64
		rows, truncated, err := expandSeedRows(context.Background(),
			func(_ context.Context, seedID uint64, _ int) ([]graphSearchRow, error) {
				requested = append(requested, seedID)
				switch seedID {
				case 1:
					return []graphSearchRow{graphTestRow(a, b, ab), graphTestRow(a, c, ac)}, nil
				case 2:
					return []graphSearchRow{graphTestRow(b, a, ab), graphTestRow(b, c, bc)}, nil
				}
				return nil, nil
			}, []uint64{1, 2}, 10)
		require.NoError(t, err)
		assert.False(t, truncated)
		require.Len(t, rows, 3, "a-b is emitted from seed 1 only")
		assert.Equal(t, []uint64{1, 2}, requested)
	})

	t.Run("row budget bounds total rows", func(t *testing.T) {
		rows, truncated, err := expandSeedRows(context.Background(),
			func(_ context.Context, seedID uint64, limit int) ([]graphSearchRow, error) {
				assert.LessOrEqual(t, limit, 3, "per-seed limit must be the remaining budget")
				if seedID == 1 {
					return []graphSearchRow{graphTestRow(a, b, ab), graphTestRow(a, c, ac)}, nil
				}
				return []graphSearchRow{graphTestRow(b, c, bc)}, nil
			}, []uint64{1, 2}, 3)
		require.NoError(t, err)
		assert.False(t, truncated)
		require.Len(t, rows, 3)
	})

	t.Run("overflow reports truncation", func(t *testing.T) {
		rows, truncated, err := expandSeedRows(context.Background(),
			func(_ context.Context, _ uint64, _ int) ([]graphSearchRow, error) {
				return []graphSearchRow{graphTestRow(a, b, ab), graphTestRow(a, c, ac)}, nil
			}, []uint64{1, 2, 3}, 3)
		require.NoError(t, err)
		assert.True(t, truncated)
		assert.Len(t, rows, 3)
	})

	t.Run("fetch error propagates", func(t *testing.T) {
		fetchErr := errors.New("connection lost")
		_, _, err := expandSeedRows(context.Background(), func(_ context.Context, _ uint64, _ int) ([]graphSearchRow, error) {
			return nil, fetchErr
		}, []uint64{1}, 3)
		assert.ErrorIs(t, err, fetchErr)
	})
}

// TestAddGraphWritesNodesThenTypeGroupedRelationships covers the write path:
// one node statement with sorted rows and chunk-union SET clauses, then one
// statement per relationship type with backtick-quoted type names.
func TestAddGraphWritesNodesThenTypeGroupedRelationships(t *testing.T) {
	stub := &stubQuerier{}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	err := repo.AddGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"}, []*types.GraphData{{
		Node: []*types.GraphNode{{Name: "z"}, {Name: "a"}, nil},
		Relation: []*types.GraphRelation{
			{Node1: "z", Node2: "a", Type: "NEAR"},
			{Node1: "a", Node2: "c", Type: "PART_OF"},
			{Node1: "a", Node2: "z", Type: "NEAR"},
			{Node1: "x", Node2: "y", Type: ""},
			nil,
		},
	}})
	require.NoError(t, err)
	require.Len(t, stub.queries, 3, "one node statement plus one per relationship type")

	// Nodes: deterministic order and union semantics.
	assert.Contains(t, stub.queries[0], "MERGE (n:`ENTITYkb`:`ENTITYdoc` {name: row.name, kg: row.knowledge_id})")
	assert.Contains(t, stub.queries[0], "ON CREATE SET n.attributes = row.attributes, n.chunks = row.chunks")
	assert.Contains(t, stub.queries[0],
		"ON MATCH SET n.chunks = n.chunks + [chunk IN row.chunks WHERE NOT chunk IN n.chunks]")
	nodes := stub.params[0]["data"].([]interface{})
	require.Len(t, nodes, 2)
	assert.Equal(t, "a", nodes[0].(map[string]interface{})["name"])
	assert.Equal(t, "z", nodes[1].(map[string]interface{})["name"])

	// Relationships: types sorted, quoted, rows canonically ordered.
	assert.Contains(t, stub.queries[1], "MERGE (a)-[r:`NEAR`]->(b)")
	assert.Contains(t, stub.queries[2], "MERGE (a)-[r:`PART_OF`]->(b)")
	near := stub.params[1]["data"].([]interface{})
	require.Len(t, near, 2)
	assert.Equal(t, "a", near[0].(map[string]interface{})["source"], "canonical order with original direction kept")
	assert.Equal(t, "z", near[0].(map[string]interface{})["target"])
	assert.Equal(t, "z", near[1].(map[string]interface{})["source"])
	assert.Equal(t, "a", near[1].(map[string]interface{})["target"])
}

func TestAddGraphQuotesPunctuatedLabelsAndTypes(t *testing.T) {
	stub := &stubQuerier{}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	err := repo.AddGraph(context.Background(),
		types.NameSpace{KnowledgeBase: "kb-`):MATCH (x)", Knowledge: "d'o"}, []*types.GraphData{{
			Relation: []*types.GraphRelation{{Node1: "a", Node2: "b", Type: "位于"}},
		}})
	require.NoError(t, err)
	require.Len(t, stub.queries, 1, "no nodes means one relationship statement only")
	assert.Contains(t, stub.queries[0], "`ENTITYkb_``):MATCH (x)`:`ENTITYd'o`")
	assert.Contains(t, stub.queries[0], "MERGE (a)-[r:`位于`]->(b)")
}

func TestAddGraphPropagatesWriteFailures(t *testing.T) {
	writeErr := errors.New("query rejected")
	stub := &stubQuerier{failOn: 1, failErr: writeErr}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	err := repo.AddGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, []*types.GraphData{
		{Node: []*types.GraphNode{{Name: "a"}}},
		{Node: []*types.GraphNode{{Name: "b"}}},
	})
	require.ErrorIs(t, err, writeErr)
	require.Len(t, stub.queries, 1, "stop on the failed statement, before the next graph")
}

func TestDelGraphDetachesAndDeletes(t *testing.T) {
	stub := &stubQuerier{}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	err := repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb", Knowledge: "doc"}})
	require.NoError(t, err)
	require.Len(t, stub.queries, 1)
	assert.Contains(t, stub.queries[0], "MATCH (n:`ENTITYkb`:`ENTITYdoc` {kg: $knowledge_id})")
	assert.Contains(t, stub.queries[0], "DETACH DELETE n")
	assert.Equal(t, "doc", stub.params[0]["knowledge_id"])

	deleteErr := errors.New("delete rejected")
	stub = &stubQuerier{failOn: 1, failErr: deleteErr}
	repo = &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	err = repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb", Knowledge: "doc"}})
	require.ErrorIs(t, err, deleteErr)
}

func TestDisabledRepositoryWarnsInsteadOfFailing(t *testing.T) {
	repo := &FalkorDBRepository{nodePrefix: "ENTITY"}
	require.NoError(t, repo.AddGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, []*types.GraphData{{}}))
	require.NoError(t, repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb"}}))
	graph, err := repo.SearchNode(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, []string{"Acme"})
	require.NoError(t, err)
	assert.Nil(t, graph)
}
