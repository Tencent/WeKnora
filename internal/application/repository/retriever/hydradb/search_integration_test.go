package hydradb

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Run against HydraDB started from ghcr.io/hydra-db/hydradb:
//
//	WEKNORA_HYDRADB_TEST_URI=bolt://127.0.0.1:7687 \
//	WEKNORA_HYDRADB_TEST_TOKEN=... \
//	go test ./internal/application/repository/retriever/hydradb -run TestHydraDBGraphRepository -v -count=1
func TestHydraDBGraphRepository(t *testing.T) {
	uri := os.Getenv("WEKNORA_HYDRADB_TEST_URI")
	token := os.Getenv("WEKNORA_HYDRADB_TEST_TOKEN")
	if uri == "" || token == "" {
		t.Skip("set WEKNORA_HYDRADB_TEST_URI and WEKNORA_HYDRADB_TEST_TOKEN")
	}
	graphName := os.Getenv("WEKNORA_HYDRADB_TEST_GRAPH")
	if graphName == "" {
		graphName = "default"
	}
	t.Setenv("HYDRADB_GRAPH", graphName)

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	driver, err := neo4j.NewDriver(uri, neo4j.BasicAuth("hydradb", token, ""))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, driver.Close(context.Background())) })
	require.NoError(t, driver.VerifyConnectivity(ctx))

	repo := NewHydraDBRepository(driver).(*Repository)
	search := NewGraphSearchRepository(driver).(*Repository)
	stamp := time.Now().UnixNano()
	namespace := types.NameSpace{
		KnowledgeBase: fmt.Sprintf("kb_%d_`", stamp),
		Knowledge:     fmt.Sprintf("doc_%d", stamp),
	}
	other := types.NameSpace{
		KnowledgeBase: namespace.KnowledgeBase + "_other",
		Knowledge:     namespace.Knowledge,
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		assert.NoError(t, repo.DelGraph(cleanupCtx, []types.NameSpace{namespace, other}))
	})

	first := &types.GraphData{
		Node: []*types.GraphNode{
			{Name: "Acme", Chunks: []string{"c1"}, Attributes: []string{"doc1 attribute"}},
			{Name: "Shanghai", Chunks: []string{"c1"}},
			{Name: "Acme Shanghai", Chunks: []string{"c1"}},
			{Name: "Isolated", Chunks: []string{"c1"}},
			{Name: "上海", Chunks: []string{"c1"}},
		},
		Relation: []*types.GraphRelation{
			{Node1: "Acme", Node2: "Shanghai", Type: "HEADQUARTERED_IN"},
			{Node1: "Shanghai", Node2: "Acme", Type: "RELATED_TO"},
			{Node1: "Acme", Node2: "Acme", Type: "SELF"},
			{Node1: "Acme Shanghai", Node2: "Shanghai", Type: "BRANCH"},
			{Node1: "上海", Node2: "Acme", Type: "属于"},
		},
	}
	require.NoError(t, repo.AddGraph(ctx, namespace, []*types.GraphData{first}))
	require.NoError(t, repo.AddGraph(ctx, namespace, []*types.GraphData{{
		Node: []*types.GraphNode{{
			Name: "Acme", Chunks: []string{"c1", "c2"}, Attributes: []string{"doc1 attribute", "second"},
		}},
		Relation: []*types.GraphRelation{
			{Node1: "Acme", Node2: "Shanghai", Type: "HEADQUARTERED_IN"},
		},
	}}))
	require.NoError(t, repo.AddGraph(ctx, other, []*types.GraphData{{
		Node: []*types.GraphNode{{Name: "Acme", Chunks: []string{"c9"}, Attributes: []string{"secret"}}},
		Relation: []*types.GraphRelation{
			{Node1: "Acme", Node2: "Acme", Type: "OTHER"},
		},
	}}))

	nodes, outgoing, incoming, err := repo.countNamespace(ctx, namespace)
	require.NoError(t, err)
	require.Equal(t, int64(5), nodes)
	t.Logf("after two adds: nodes=%d outgoing=%d incoming=%d", nodes, outgoing, incoming)

	found, err := repo.SearchNode(ctx, namespace, []string{"Acme"})
	require.NoError(t, err)
	require.Equal(t, "Acme", found.Node[0].Name)
	require.Equal(t, "Acme Shanghai", found.Node[1].Name)
	requireNode(t, found, "Acme", namespace.Knowledge, []string{"c1", "c2"}, []string{"doc1 attribute"})
	requireNode(t, found, "上海", namespace.Knowledge, []string{"c1"}, nil)
	require.NotContains(t, nodeNames(found), "Isolated")
	requireRelation(t, found, "HEADQUARTERED_IN", "Acme", "Shanghai")
	requireRelation(t, found, "RELATED_TO", "Shanghai", "Acme")
	requireRelation(t, found, "SELF", "Acme", "Acme")
	requireRelation(t, found, "属于", "上海", "Acme")
	require.Equal(t, 1, countType(found, "HEADQUARTERED_IN"))
	t.Logf("SearchNode Acme: %d nodes / %d relations", len(found.Node), len(found.Relation))

	isolated, err := repo.SearchNode(ctx, namespace, []string{"Isolated"})
	require.NoError(t, err)
	require.Empty(t, isolated.Node)
	require.Empty(t, isolated.Relation)

	chinese, err := repo.SearchNode(ctx, namespace, []string{"海"})
	require.NoError(t, err)
	require.Equal(t, "上海", chinese.Node[0].Name)

	kbOnly := types.NameSpace{KnowledgeBase: namespace.KnowledgeBase}
	public, err := search.SearchGraph(ctx, kbOnly, "Acme")
	require.NoError(t, err)
	require.NotNil(t, public.Graph)
	require.Equal(t, "Acme", public.Graph.Node[0].Name)
	require.Empty(t, public.TruncationReasons)
	for _, node := range public.Graph.Node {
		require.NotEqual(t, "c9", firstChunk(node))
	}
	t.Logf("SearchGraph Acme: %d nodes / %d relations", len(public.Graph.Node), len(public.Graph.Relation))

	onlyIsolated, err := search.SearchGraph(ctx, kbOnly, "Isolated")
	require.NoError(t, err)
	require.Len(t, onlyIsolated.Graph.Node, 1)
	require.Empty(t, onlyIsolated.Graph.Relation)

	miss, err := search.SearchGraph(ctx, kbOnly, "no match")
	require.NoError(t, err)
	require.Empty(t, miss.Graph.Node)
	require.Empty(t, miss.Graph.Relation)

	require.NoError(t, repo.DelGraph(ctx, []types.NameSpace{namespace}))
	nodes, outgoing, incoming, err = repo.countNamespace(ctx, namespace)
	require.NoError(t, err)
	require.Zero(t, nodes)
	require.Zero(t, outgoing)
	require.Zero(t, incoming)
	t.Logf("after DelGraph: nodes=%d outgoing=%d incoming=%d", nodes, outgoing, incoming)

	otherNodes, otherOut, otherIn, err := repo.countNamespace(ctx, other)
	require.NoError(t, err)
	require.Equal(t, int64(1), otherNodes)
	require.NotZero(t, otherOut+otherIn)
	require.NoError(t, repo.DelGraph(ctx, []types.NameSpace{other}))
	otherNodes, otherOut, otherIn, err = repo.countNamespace(ctx, other)
	require.NoError(t, err)
	require.Zero(t, otherNodes)
	require.Zero(t, otherOut)
	require.Zero(t, otherIn)
	t.Logf("other namespace cleared: nodes=%d outgoing=%d incoming=%d", otherNodes, otherOut, otherIn)
}

func requireNode(t *testing.T, graph *types.GraphData, name, knowledge string, chunks, attributes []string) {
	t.Helper()
	for _, node := range graph.Node {
		if node.Name != name {
			continue
		}
		require.Equal(t, knowledge, node.KnowledgeID)
		require.Equal(t, chunks, node.Chunks)
		if attributes != nil {
			require.Equal(t, attributes, node.Attributes)
		}
		return
	}
	t.Fatalf("missing node %s", name)
}

func requireRelation(t *testing.T, graph *types.GraphData, kind, source, target string) {
	t.Helper()
	for _, relation := range graph.Relation {
		if relation.Type == kind && relation.Node1 == source && relation.Node2 == target {
			require.NotEmpty(t, relation.ID)
			require.NotEmpty(t, relation.SourceID)
			require.NotEmpty(t, relation.TargetID)
			return
		}
	}
	t.Fatalf("missing %s %s -> %s", kind, source, target)
}

func countType(graph *types.GraphData, kind string) int {
	n := 0
	for _, relation := range graph.Relation {
		if relation.Type == kind {
			n++
		}
	}
	return n
}

func nodeNames(graph *types.GraphData) []string {
	names := make([]string, len(graph.Node))
	for i, node := range graph.Node {
		names[i] = node.Name
	}
	return names
}

func firstChunk(node *types.GraphNode) string {
	if len(node.Chunks) == 0 {
		return ""
	}
	return node.Chunks[0]
}
