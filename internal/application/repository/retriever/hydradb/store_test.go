package hydradb

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestNodeIDIsStableNonNegativeAndScoped(t *testing.T) {
	ns := types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"}
	first := nodeID(ns, "Acme")
	require.GreaterOrEqual(t, first, int64(0))
	require.Equal(t, first, nodeID(ns, "Acme"))
	require.NotEqual(t, first, nodeID(ns, "上海"))
	require.NotEqual(t, first, nodeID(types.NameSpace{KnowledgeBase: "kb", Knowledge: "other"}, "Acme"))
	require.NotEqual(t, first, nodeID(types.NameSpace{KnowledgeBase: "other", Knowledge: "doc"}, "Acme"))
	require.NotEqual(t, relationshipID(first, first), first)
}

func TestSplitBatchesCapsAt1024(t *testing.T) {
	rows := make([]int, 1025)
	parts := splitBatches(rows, 5000)
	require.Len(t, parts, 2)
	require.Len(t, parts[0], hydradbBatchSize)
	require.Len(t, parts[1], 1)
	require.LessOrEqual(t, hydradbBatchSize, 1024)
	require.Nil(t, splitBatches([]int{}, 10))
	require.Len(t, splitBatches(rows[:10], 0), 1)
}

func TestMergeListsKeepsFirstSeenOrder(t *testing.T) {
	require.Equal(t, []string{"c1", "c2", "c3"}, mergeLists([]string{"c1", "c2"}, []string{"c2", "c3"}))
	require.Equal(t, []string{"a"}, mergeLists(nil, []string{"a", "a"}))
	require.Empty(t, mergeLists(nil, nil))
	require.Equal(t, `["c1","c2"]`, encodeList([]string{"c1", "c2"}))
	decoded, err := decodeList(`["c1","c2"]`)
	require.NoError(t, err)
	require.Equal(t, []string{"c1", "c2"}, decoded)
	decoded, err = decodeList(nil)
	require.NoError(t, err)
	require.Empty(t, decoded)
}

func TestFilterOrderedIsClientSideAndDeterministic(t *testing.T) {
	nodes := []storedNode{
		{id: 3, name: "Acme Shanghai", kg: "d1"},
		{id: 2, name: "Acme", kg: "d2"},
		{id: 1, name: "Acme", kg: "d1"},
		{id: 4, name: "上海", kg: "d1"},
		{id: 5, name: "Other", kg: "d1"},
	}
	got := filterOrdered(nodes, []string{"Acme", "海"})
	require.Equal(t, []string{"Acme", "Acme", "上海", "Acme Shanghai"}, namesOf(got))
	require.Equal(t, []int64{1, 2, 4, 3}, idsOf(got))
	require.Equal(t, namesOf(got), namesOf(filterOrdered(nodes, []string{"海", "Acme"})))
	require.Empty(t, filterOrdered(nodes, []string{""}))
	require.Empty(t, filterOrdered(nodes, []string{"acme"}))
	require.NotContains(t, scanCypher("n.kb = $kb", false), "CONTAINS")
	require.NotContains(t, scanCypher("n.kb = $kb", true), " IN ")
}

func TestCypherShapes(t *testing.T) {
	nodeQuery := nodeUpsertCypher()
	require.Contains(t, nodeQuery, "UNWIND $rows AS row")
	require.Contains(t, nodeQuery, "MERGE (n {id: row.id})")
	require.Contains(t, nodeQuery, "SET n:Entity, n.name = row.name")
	require.Equal(t, 1, strings.Count(nodeQuery, "SET n:"))
	require.NotContains(t, nodeQuery, "+=")
	require.NotContains(t, nodeQuery, "CONTAINS")

	edgeQuery := edgeUpsertCypher()
	require.Contains(t, edgeQuery, "MERGE (s)-[r:RELATED {id: row.rel}]->(d)")
	require.Contains(t, edgeQuery, "SET r.kinds = row.kinds")
	require.NotContains(t, edgeQuery, "CREATE ")

	deleteQuery := deleteNodesCypher()
	require.Contains(t, deleteQuery, "UNWIND $ids AS row")
	require.Contains(t, deleteQuery, "MATCH (n {id: row.vertex})")
	require.Contains(t, deleteQuery, "DETACH DELETE n")
	require.NotContains(t, deleteQuery, "apoc.")
}

func TestClipUsesRunes(t *testing.T) {
	node := clipNode(&types.GraphNode{
		Name:        strings.Repeat("中", 600),
		KnowledgeID: strings.Repeat("k", 200),
		Chunks:      strings.Split(strings.Repeat("c,", 600), ","),
		Attributes:  []string{strings.Repeat("属", 3000)},
		ID:          "42",
	})
	require.Equal(t, graphSearchNameRunes, utf8.RuneCountInString(node.Name))
	require.Equal(t, graphSearchKnowledgeRunes, utf8.RuneCountInString(node.KnowledgeID))
	require.Len(t, node.Chunks, graphSearchChunkItems)
	require.Equal(t, graphSearchAttributeRunes, utf8.RuneCountInString(node.Attributes[0]))
	require.Greater(t, len(node.Attributes[0]), graphSearchAttributeRunes)
	require.Equal(t, "42", node.ID)

	relation := clipGraph(&types.GraphData{Relation: []*types.GraphRelation{{
		Type: strings.Repeat("关", 200), ID: "9", SourceID: "1", TargetID: "2",
	}}}).Relation[0]
	require.Equal(t, graphSearchTypeRunes, utf8.RuneCountInString(relation.Type))
	require.Equal(t, "9", relation.ID)
}

func namesOf(nodes []storedNode) []string {
	out := make([]string, len(nodes))
	for i, node := range nodes {
		out[i] = node.name
	}
	return out
}

func idsOf(nodes []storedNode) []int64 {
	out := make([]int64, len(nodes))
	for i, node := range nodes {
		out[i] = node.id
	}
	return out
}
