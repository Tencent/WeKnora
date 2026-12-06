package hydradb

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/require"
)

func TestSearchGraphRequiresOneKnowledgeBase(t *testing.T) {
	repo := &Repository{driver: &scriptDriver{}, graph: "default"}
	_, err := repo.SearchGraph(context.Background(), types.NameSpace{}, "Acme")
	require.Error(t, err)
	_, err = repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb", Knowledge: "doc"}, "Acme")
	require.Error(t, err)
}

func TestSearchGraphCapsSeedsAndKeepsExactNameFirst(t *testing.T) {
	nodes := make([]*scriptResult, 1)
	page := make([]*neo4j.Record, types.GraphSearchMaxSeeds+1)
	page[0] = nodeRecord(1, "Cap", "kb", "doc", `["c1"]`, `[]`)
	for i := 1; i <= types.GraphSearchMaxSeeds; i++ {
		page[i] = nodeRecord(int64(i+1), fmt.Sprintf("Cap %03d", i), "kb", "doc", `["c1"]`, `[]`)
	}
	nodes[0] = &scriptResult{records: page}
	driver := &scriptDriver{script: nodes}
	repo := &Repository{driver: driver, graph: "default"}
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "Cap")
	require.NoError(t, err)
	require.Len(t, result.Graph.Node, types.GraphSearchMaxSeeds)
	require.Equal(t, "Cap", result.Graph.Node[0].Name)
	require.Contains(t, result.TruncationReasons, "candidate_seeds")
	require.NotContains(t, result.TruncationReasons, "candidate_relations")
	require.NotContains(t, driver.queries[0], "CONTAINS")
}

func TestSearchGraphCapsRelations(t *testing.T) {
	hub := nodeRecord(1, "Hub", "kb", "doc", `["c1"]`, `[]`)
	edges := make([]*neo4j.Record, types.GraphSearchMaxRows+1)
	for i := range edges {
		edges[i] = edgeRecord(int64(i+2), fmt.Sprintf("Leaf %d", i), "kb", "doc", `["c1"]`, `[]`, `["CONNECTS"]`)
	}
	driver := &scriptDriver{script: []*scriptResult{
		{records: []*neo4j.Record{hub}},
		{records: edges},
	}}
	repo := &Repository{driver: driver, graph: "default"}
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "Hub")
	require.NoError(t, err)
	require.Len(t, result.Graph.Relation, types.GraphSearchMaxRows)
	require.Contains(t, result.TruncationReasons, "candidate_relations")
	require.Equal(t, "Hub", result.Graph.Node[0].Name)
	require.Equal(t, "CONNECTS", result.Graph.Relation[0].Type)
}

func TestSearchGraphProjectsLongFieldsInProcess(t *testing.T) {
	raw := strings.TrimRight(strings.Repeat(`"c",`, 600), ",")
	driver := &scriptDriver{script: []*scriptResult{{records: []*neo4j.Record{
		nodeRecord(1, strings.Repeat("名", 600), "kb", "doc", "["+raw+"]", `["`+strings.Repeat("属", 3000)+`"]`),
	}}}}
	repo := &Repository{driver: driver, graph: "default"}
	result, err := repo.SearchGraph(context.Background(), types.NameSpace{KnowledgeBase: "kb"}, "名")
	require.NoError(t, err)
	require.Len(t, result.Graph.Node, 1)
	require.Len(t, result.Graph.Node[0].Chunks, graphSearchChunkItems)
	require.Equal(t, graphSearchAttributeRunes, len([]rune(result.Graph.Node[0].Attributes[0])))
	require.Equal(t, graphSearchNameRunes, len([]rune(result.Graph.Node[0].Name)))
}
