package hydradb

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestDelGraphUsesSeparateBoundedBatches(t *testing.T) {
	ids := make([]int64, hydradbBatchSize+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	driver := &scriptDriver{script: []*scriptResult{
		idResult(ids[:hydradbBatchSize]...),
		idResult(),
		idResult(ids[hydradbBatchSize]),
		idResult(),
		idResult(),
	}}
	repo := &Repository{driver: driver, graph: "default"}
	err := repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb", Knowledge: "doc"}})
	require.NoError(t, err)

	deletes := 0
	for i, query := range driver.queries {
		if !strings.Contains(query, "DETACH DELETE") {
			continue
		}
		deletes++
		payload := driver.params[i]["ids"].([]map[string]any)
		require.LessOrEqual(t, len(payload), hydradbBatchSize)
		require.Equal(t, "vertex", singleKey(payload[0]))
	}
	require.Equal(t, 2, deletes)
	require.Len(t, driver.params[1]["ids"].([]map[string]any), hydradbBatchSize)
	require.Len(t, driver.params[3]["ids"].([]map[string]any), 1)
	require.Equal(t, driver.opens, len(driver.queries))
	for _, database := range driver.databases {
		require.Equal(t, "default", database)
	}
}

func TestDelGraphStopsWhenABatchDoesNotAdvance(t *testing.T) {
	driver := &scriptDriver{script: []*scriptResult{
		idResult(7),
		idResult(),
		idResult(7),
	}}
	repo := &Repository{driver: driver, graph: "graphs"}
	err := repo.DelGraph(context.Background(), []types.NameSpace{{KnowledgeBase: "kb"}})
	require.ErrorContains(t, err, "no progress")
	deletes := 0
	for _, query := range driver.queries {
		if strings.Contains(query, "DETACH DELETE") {
			deletes++
		}
	}
	require.Equal(t, 1, deletes)
	require.Equal(t, []string{"graphs", "graphs", "graphs"}, driver.databases)
}

func TestDelGraphRejectsAnEmptyNamespaceWithoutAQuery(t *testing.T) {
	driver := &scriptDriver{}
	repo := &Repository{driver: driver, graph: "default"}
	err := repo.DelGraph(context.Background(), []types.NameSpace{{}})
	require.ErrorIs(t, err, errEmptyNamespace)
	require.Zero(t, driver.opens)
}

func TestNilDriverIsANoop(t *testing.T) {
	repo := &Repository{}
	ctx := context.Background()
	require.NoError(t, repo.AddGraph(ctx, types.NameSpace{KnowledgeBase: "kb"}, []*types.GraphData{{
		Node: []*types.GraphNode{{Name: "Acme"}},
	}}))
	require.NoError(t, repo.DelGraph(ctx, []types.NameSpace{{KnowledgeBase: "kb"}}))
	graph, err := repo.SearchNode(ctx, types.NameSpace{KnowledgeBase: "kb"}, []string{"Acme"})
	require.NoError(t, err)
	require.Nil(t, graph)
	candidates, err := repo.SearchGraph(ctx, types.NameSpace{KnowledgeBase: "kb"}, "Acme")
	require.NoError(t, err)
	require.Nil(t, candidates)
}

func singleKey(row map[string]any) string {
	for key := range row {
		return key
	}
	return ""
}
