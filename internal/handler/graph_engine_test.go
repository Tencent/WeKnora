package handler

import (
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"github.com/stretchr/testify/require"
)

type graphDriverStub struct {
	neo4j.Driver
}

func TestGetGraphDatabaseEngine(t *testing.T) {
	handler := &SystemHandler{}
	require.Equal(t, "Not Enabled", handler.getGraphDatabaseEngine())

	handler.neo4jDriver = graphDriverStub{}
	t.Setenv("GRAPH_DATABASE_ENGINE", "")
	require.Equal(t, "Neo4j", handler.getGraphDatabaseEngine())

	t.Setenv("GRAPH_DATABASE_ENGINE", "neo4j")
	require.Equal(t, "Neo4j", handler.getGraphDatabaseEngine())

	t.Setenv("GRAPH_DATABASE_ENGINE", "hydradb")
	require.Equal(t, "HydraDB", handler.getGraphDatabaseEngine())

	handler.neo4jDriver = nil
	require.Equal(t, "Not Enabled", handler.getGraphDatabaseEngine())
}
