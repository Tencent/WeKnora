package neo4j

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAddGraphConcurrentRelationshipIntegration(t *testing.T) {
	uri := os.Getenv("WEKNORA_NEO4J_TEST_URI")
	if uri == "" {
		t.Skip("set WEKNORA_NEO4J_TEST_URI to run the live Neo4j regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	driver, err := neo4j.NewDriver(uri, neo4j.NoAuth(), func(cfg *config.Config) {
		// Surface the first deadlock instead of letting the managed retry hide it.
		cfg.MaxTransactionRetryTime = 0
	})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, driver.Close(context.Background())) })
	require.NoError(t, driver.VerifyConnectivity(ctx))
	repo := NewNeo4jRepository(driver).(*Neo4jRepository)
	namespace := types.NameSpace{
		KnowledgeBase: "graph_write",
		Knowledge:     fmt.Sprintf("doc_%d", time.Now().UnixNano()),
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, err := neo4j.ExecuteQuery(
			cleanupCtx,
			driver,
			"MATCH (n:"+repo.Label(namespace)+") DETACH DELETE n",
			nil,
			neo4j.EagerResultTransformer,
		)
		assert.NoError(t, err)
	})

	wantChunks := map[string][]string{"a": {"seed"}, "z": {"seed"}}
	require.NoError(t, repo.AddGraph(ctx, namespace, []*types.GraphData{{
		Node: []*types.GraphNode{
			{Name: "z", Chunks: []string{"seed"}, Attributes: []string{"original z"}},
			{Name: "a", Chunks: []string{"seed"}, Attributes: []string{"original a"}},
		},
	}}))

	var workers sync.WaitGroup
	start := make(chan struct{})
	failures := make(chan error, 16)
	for i := range cap(failures) {
		chunk := fmt.Sprintf("chunk_%d", i)
		source, target := "a", "z"
		if i%2 == 0 {
			source, target = target, source
		}
		// Mix batches with omitted endpoints and the complete batches passed by extraction.
		nodes := []*types.GraphNode{{Name: source, Chunks: []string{chunk}}}
		wantChunks[source] = append(wantChunks[source], chunk)
		if i%4 == 0 {
			nodes = append(nodes, &types.GraphNode{Name: target, Chunks: []string{chunk}})
			wantChunks[target] = append(wantChunks[target], chunk)
		}
		batch := []*types.GraphData{{
			Node:     nodes,
			Relation: []*types.GraphRelation{{Node1: source, Node2: target, Type: "RELATED"}},
		}}
		workers.Go(func() {
			<-start
			for range 8 {
				if err := repo.AddGraph(ctx, namespace, batch); err != nil {
					failures <- err
					return
				}
			}
		})
	}
	close(start)
	workers.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}

	// Relationship-only batches can still create an endpoint and a self-loop.
	require.NoError(t, repo.AddGraph(ctx, namespace, []*types.GraphData{{
		Relation: []*types.GraphRelation{{Node1: "new", Node2: "new", Type: "SELF"}},
	}}))
	graph, err := repo.SearchNode(ctx, namespace, []string{"a", "z", "new"})
	require.NoError(t, err)
	require.Len(t, graph.Node, 3)
	for _, node := range graph.Node {
		assert.Equal(t, namespace.Knowledge, node.KnowledgeID)
		assert.ElementsMatch(t, wantChunks[node.Name], node.Chunks)
		if node.Name == "new" {
			assert.Empty(t, node.Attributes)
		} else {
			assert.Equal(t, []string{"original " + node.Name}, node.Attributes)
		}
	}
	var edges []string
	for _, relation := range graph.Relation {
		edges = append(edges, fmt.Sprintf("%s-%s->%s", relation.Node1, relation.Type, relation.Node2))
	}
	assert.ElementsMatch(t, []string{"a-RELATED->z", "z-RELATED->a", "new-SELF->new"}, edges)
}
