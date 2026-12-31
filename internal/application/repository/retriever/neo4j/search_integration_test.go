package neo4j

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

// Run against a disposable Neo4j instance with authentication disabled:
// Set WEKNORA_NEO4J_TEST_URI=bolt://127.0.0.1:7687, then run:
// go test ./internal/application/repository/retriever/neo4j -run Integration
func TestSearchNodeIntegration(t *testing.T) {
	uri := os.Getenv("WEKNORA_NEO4J_TEST_URI")
	if uri == "" {
		t.Skip("set WEKNORA_NEO4J_TEST_URI to run the live Neo4j regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	driver, err := neo4j.NewDriver(uri, neo4j.NoAuth())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, driver.Close(context.Background())) })
	require.NoError(t, driver.VerifyConnectivity(ctx))
	repo := NewNeo4jRepository(driver).(*Neo4jRepository)
	namespace := types.NameSpace{KnowledgeBase: fmt.Sprintf("graph_regression_%d", time.Now().UnixNano())}
	label := repo.Label(namespace)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, cleanupErr := neo4j.ExecuteQuery(cleanupCtx, driver, "MATCH (n:"+label+") DETACH DELETE n",
			nil, neo4j.EagerResultTransformer)
		assert.NoError(t, cleanupErr)
	})
	_, err = neo4j.ExecuteQuery(ctx, driver, `
		CREATE (a1:`+label+` {name: 'Acme', kg: 'doc1', chunks: ['c1'], attributes: ['doc1 attribute']}),
		       (b1:`+label+` {name: 'Shanghai', kg: 'doc1', chunks: ['c1'], attributes: []}),
		       (a2:`+label+` {name: 'Acme', kg: 'doc2', chunks: ['c2'], attributes: ['doc2 attribute']}),
		       (b2:`+label+` {name: 'Shanghai', kg: 'doc2', chunks: ['c2'], attributes: []}),
		       (a1)-[:HEADQUARTERED_IN]->(b1), (a2)-[:HAS_BRANCH_IN]->(b2),
		       (b1)-[:RELATED_TO]->(a1), (a1)-[:SELF]->(a1)
	`, nil, neo4j.EagerResultTransformer)
	require.NoError(t, err)
	t.Run("deduplicate before the row cap", func(t *testing.T) {
		query, params := graphSearchCypher(repo.Labels(namespace), []string{"Acme", "Shanghai"})
		params["maxRows"] = 5 // Four stored edges; duplicate endpoint matches must not fill this fifth slot.
		result, queryErr := neo4j.ExecuteQuery(ctx, driver, query, params, neo4j.EagerResultTransformer)
		require.NoError(t, queryErr)
		require.Len(t, result.Records, 4)
		params["maxRows"] = 1
		result, queryErr = neo4j.ExecuteQuery(ctx, driver, query, params, neo4j.EagerResultTransformer)
		require.NoError(t, queryErr)
		require.Len(t, result.Records, 1)
	})
	for _, seeds := range [][]string{{"Shanghai"}, {"Acme"}, {"Acme", "Shanghai"}} {
		t.Run(fmt.Sprint(seeds), func(t *testing.T) {
			graph, searchErr := repo.SearchNode(ctx, namespace, seeds)
			require.NoError(t, searchErr)
			require.Len(t, graph.Node, 4)
			assert.Equal(t, seeds[0], graph.Node[0].Name, "the best seed still supplies evidence first")
			var sources, attributes []string
			for _, node := range graph.Node {
				if node.Name == "Acme" {
					sources = append(sources, node.KnowledgeID+":"+node.Chunks[0])
					attributes = append(attributes, node.Attributes...)
				}
			}
			assert.ElementsMatch(t, []string{"doc1:c1", "doc2:c2"}, sources)
			assert.ElementsMatch(t, []string{"doc1 attribute", "doc2 attribute"}, attributes)
			wantRelations := 4
			if len(seeds) == 1 && seeds[0] == "Shanghai" {
				wantRelations = 3 // The self-loop has no Shanghai endpoint.
			}
			require.Len(t, graph.Relation, wantRelations)
			for _, relation := range graph.Relation {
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

// Uses the same optional disposable instance as TestSearchNodeIntegration,
// with APOC Core enabled as in the supported deployment.
func TestDeleteGraphIntegration(t *testing.T) {
	uri := os.Getenv("WEKNORA_NEO4J_TEST_URI")
	if uri == "" {
		t.Skip("set WEKNORA_NEO4J_TEST_URI to exercise batched deletion")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	driver, err := neo4j.NewDriver(uri, neo4j.NoAuth())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, driver.Close(context.Background())) })
	repo := NewNeo4jRepository(driver).(*Neo4jRepository)
	runID := fmt.Sprintf("scope_%d", time.Now().UnixNano())
	target := types.NameSpace{KnowledgeBase: runID + " team A", Knowledge: "doc"}
	other := types.NameSpace{KnowledgeBase: runID + " team B", Knowledge: "doc"}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := neo4j.ExecuteQuery(cleanup, driver, "MATCH (n {test_run: $run}) DETACH DELETE n",
			map[string]any{"run": runID}, neo4j.EagerResultTransformer)
		assert.NoError(t, err)
	})
	for _, ns := range []types.NameSpace{target, other} {
		_, err := neo4j.ExecuteQuery(ctx, driver, `
			CREATE (a:$($labels) {kg: $doc, test_run: $run}),
			       (b:$($labels) {kg: $doc, test_run: $run}),
			       (a)-[:RELATED]->(b)`,
			map[string]any{"run": runID, "labels": repo.Labels(ns), "doc": ns.Knowledge}, neo4j.EagerResultTransformer)
		require.NoError(t, err)
	}
	require.NoError(t, repo.DelGraph(ctx, []types.NameSpace{target}))
	result, err := neo4j.ExecuteQuery(ctx, driver, `
		MATCH (n {test_run: $run}) OPTIONAL MATCH (n)-[r]->()
		RETURN labels(n) AS scope, count(n) AS nodes, count(r) AS edges`,
		map[string]any{"run": runID}, neo4j.EagerResultTransformer)
	require.NoError(t, err)
	require.Len(t, result.Records, 1)
	labels, _, err := neo4j.GetRecordValue[[]any](result.Records[0], "scope")
	require.NoError(t, err)
	require.ElementsMatch(t, repo.Labels(other), labels)
	require.Equal(t, int64(2), result.Records[0].Values[1])
	require.Equal(t, int64(1), result.Records[0].Values[2])
}
