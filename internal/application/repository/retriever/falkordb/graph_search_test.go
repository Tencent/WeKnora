package falkordb

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestGraphSearchLabelAndDisabledBackend(t *testing.T) {
	repo := &FalkorDBRepository{nodePrefix: "ENTITY"}
	label, err := repo.graphSearchLabel(types.NameSpace{KnowledgeBase: "kb-`):MATCH (x)"})
	require.NoError(t, err)
	require.Equal(t, "`ENTITYkb_``):MATCH (x)`", label)
	_, err = repo.graphSearchLabel(types.NameSpace{})
	require.Error(t, err)
	_, err = repo.graphSearchLabel(types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"})
	require.Error(t, err)
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "Acme")
	require.NoError(t, err)
	require.Nil(t, result)
}

// TestSearchGraphEmptySeedProbeStopsEarly pins the public-search flow on the
// stub: the probe is read-only with a server-side timeout, and an empty probe
// returns before any expansion runs.
func TestSearchGraphEmptySeedProbeStopsEarly(t *testing.T) {
	stub := &stubQuerier{}
	repo := &FalkorDBRepository{graph: stub, nodePrefix: "ENTITY"}
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "Acme")
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Empty(t, result.Graph.Node)
	require.Empty(t, result.Graph.Relation)
	require.Empty(t, result.TruncationReasons)
	require.Len(t, stub.queries, 1, "no expansion without seeds")
	assert.True(t, stub.ro[0])
	require.NotNil(t, stub.options[0])
	assert.Contains(t, stub.queries[0], "MATCH (n:`ENTITYkb`)")
	assert.Contains(t, stub.queries[0], "WHERE n.name CONTAINS $query")
	assert.Contains(t, stub.queries[0], fmt.Sprintf("LIMIT %d", types.GraphSearchMaxSeeds+1))
	assert.Equal(t, "Acme", stub.params[0]["query"])
}

// TestDecodeGraphSearchNodeBoundsFields pins the public field caps: every
// bound is rune-based, lists are capped before their items, and missing
// identity is rejected.
func TestDecodeGraphSearchNodeBoundsFields(t *testing.T) {
	longName := strings.Repeat("安", 600)
	longChunk := strings.Repeat("c", 200)
	chunks := make([]interface{}, 600)
	for i := range chunks {
		chunks[i] = longChunk
	}
	attributes := make([]interface{}, 25)
	for i := range attributes {
		attributes[i] = strings.Repeat("中", 3000)
	}
	node := graphTestNode(7, longName, "doc", "c1")
	node.Properties["chunks"] = chunks
	node.Properties["attributes"] = attributes

	decoded, err := decodeGraphSearchNode(node)
	require.NoError(t, err)
	assert.Equal(t, "7", decoded.ID)
	assert.Len(t, []rune(decoded.Name), graphSearchNameLimit)
	assert.Len(t, decoded.Chunks, graphSearchChunkListLimit)
	for _, chunk := range decoded.Chunks {
		assert.Len(t, chunk, graphSearchChunkLimit)
	}
	assert.Len(t, decoded.Attributes, graphSearchAttrListLimit)
	assert.Len(t, []rune(decoded.Attributes[0]), graphSearchAttributeLimit)

	// Missing or empty identity is rejected, like the Neo4j projection.
	noName := falkordb.NodeNew(nil, "", map[string]interface{}{"kg": "doc"})
	noName.ID = 9
	_, err = decodeGraphSearchNode(noName)
	require.Error(t, err)
	noKG := graphTestNode(9, "Acme", "", "c1")
	_, err = decodeGraphSearchNode(noKG)
	require.Error(t, err)
	// Invalid list property types are rejected.
	badChunks := graphTestNode(9, "Acme", "doc", "c1")
	badChunks.Properties["chunks"] = 17
	_, err = decodeGraphSearchNode(badChunks)
	require.Error(t, err)
}

func TestClipRunesKeepsCharactersNotBytes(t *testing.T) {
	assert.Equal(t, "安安", clipRunes("安安", 5))
	assert.Len(t, []rune(clipRunes(strings.Repeat("安", 10), 3)), 3)
	assert.Equal(t, "abc", clipRunes("abc", 3))
	assert.Equal(t, "abc", clipRunes("abcd", 3))
}

// TestSearchNodeIntegration runs the internal retrieval path against a
// disposable FalkorDB instance:
//
//	Set WEKNORA_FALKORDB_TEST_ADDR=127.0.0.1:6379, then run:
//	go test ./internal/application/repository/retriever/falkordb -run Integration
func TestSearchNodeIntegration(t *testing.T) {
	addr := os.Getenv("WEKNORA_FALKORDB_TEST_ADDR")
	if addr == "" {
		t.Skip("set WEKNORA_FALKORDB_TEST_ADDR to run the live FalkorDB regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	client, err := falkordb.FalkorDBNew(&falkordb.ConnectionOption{Addr: addr})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Conn.Close()) })
	require.NoError(t, client.Conn.Ping(ctx).Err())
	repo := NewFalkorDBRepository(client).(*FalkorDBRepository)
	graph := client.SelectGraph(graphName)
	namespace := types.NameSpace{KnowledgeBase: fmt.Sprintf("graph_regression_%d", time.Now().UnixNano())}
	label := repo.labelExpr(namespace)
	t.Cleanup(func() {
		_, cleanupErr := graph.Query("MATCH (n:"+label+") DETACH DELETE n", nil, nil)
		assert.NoError(t, cleanupErr)
	})
	_, err = graph.Query(`
		CREATE (a1:`+label+` {name: 'Acme', kg: 'doc1', chunks: ['c1'], attributes: ['doc1 attribute']}),
		       (b1:`+label+` {name: 'Shanghai', kg: 'doc1', chunks: ['c1'], attributes: []}),
		       (a2:`+label+` {name: 'Acme', kg: 'doc2', chunks: ['c2'], attributes: ['doc2 attribute']}),
		       (b2:`+label+` {name: 'Shanghai', kg: 'doc2', chunks: ['c2'], attributes: []}),
		       (a1)-[:HEADQUARTERED_IN]->(b1), (a2)-[:HAS_BRANCH_IN]->(b2),
		       (b1)-[:RELATED_TO]->(a1), (a1)-[:SELF]->(a1)
	`, nil, nil)
	require.NoError(t, err)
	// Re-run the write path over the same entities: MERGE must not duplicate
	// nodes and the chunk union must accumulate.
	require.NoError(t, repo.AddGraph(ctx, namespace, []*types.GraphData{{
		Node: []*types.GraphNode{{Name: "Acme", Chunks: []string{"c9"}}},
	}}))
	for _, seeds := range [][]string{{"Shanghai"}, {"Acme"}, {"Acme", "Shanghai"}} {
		t.Run(fmt.Sprint(seeds), func(t *testing.T) {
			result, searchErr := repo.SearchNode(ctx, namespace, seeds)
			require.NoError(t, searchErr)
			require.Len(t, result.Node, 4)
			assert.Equal(t, seeds[0], result.Node[0].Name, "the best seed still supplies evidence first")
			var sources, acmeChunks []string
			for _, node := range result.Node {
				if node.Name == "Acme" {
					sources = append(sources, node.KnowledgeID+":"+node.Chunks[0])
					acmeChunks = append(acmeChunks, node.Chunks...)
				}
			}
			assert.ElementsMatch(t, []string{"doc1:c1", "doc2:c2"}, sources)
			assert.ElementsMatch(t, []string{"c1", "c2", "c9"}, acmeChunks,
				"re-ingestion unions chunks instead of duplicating nodes")
			wantRelations := 4
			if len(seeds) == 1 && seeds[0] == "Shanghai" {
				wantRelations = 3 // The self-loop has no Shanghai endpoint.
			}
			require.Len(t, result.Relation, wantRelations)
			for _, relation := range result.Relation {
				switch relation.Type {
				case "HEADQUARTERED_IN", "HAS_BRANCH_IN":
					assert.Equal(t, "Acme", relation.Node1)
					assert.Equal(t, "Shanghai", relation.Node2)
				case "RELATED_TO":
					assert.Equal(t, "Shanghai", relation.Node1)
					assert.Equal(t, "Acme", relation.Node2)
				case "SELF":
					assert.Equal(t, relation.SourceID, relation.TargetID)
				}
			}
		})
	}
}
