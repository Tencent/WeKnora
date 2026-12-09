package container

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSelectedGraphEngine(t *testing.T) {
	t.Setenv("GRAPH_DATABASE_ENGINE", "")
	engine, err := selectedGraphEngine()
	require.NoError(t, err)
	require.Equal(t, graphEngineNeo4j, engine)

	t.Setenv("GRAPH_DATABASE_ENGINE", "Neo4j")
	engine, err = selectedGraphEngine()
	require.NoError(t, err)
	require.Equal(t, graphEngineNeo4j, engine)

	t.Setenv("GRAPH_DATABASE_ENGINE", " hydradb ")
	engine, err = selectedGraphEngine()
	require.NoError(t, err)
	require.Equal(t, graphEngineHydraDB, engine)

	t.Setenv("GRAPH_DATABASE_ENGINE", "memgraph")
	_, err = selectedGraphEngine()
	require.Error(t, err)
}

func TestInitHydraDBClientRejectsMissingCredentials(t *testing.T) {
	t.Setenv("NEO4J_ENABLE", "true")
	t.Setenv("GRAPH_DATABASE_ENGINE", "hydradb")
	t.Setenv("HYDRADB_URI", "bolt://127.0.0.1:7687")
	t.Setenv("HYDRADB_TOKEN", "")
	started := time.Now()
	driver, err := initHydraDBClient()
	require.Error(t, err)
	require.Nil(t, driver)
	require.Less(t, time.Since(started), 2*time.Second)

	t.Setenv("NEO4J_ENABLE", "false")
	driver, err = initHydraDBClient()
	require.NoError(t, err)
	require.Nil(t, driver)
}

func TestInitHydraDBClientLive(t *testing.T) {
	uri := os.Getenv("WEKNORA_HYDRADB_TEST_URI")
	token := os.Getenv("WEKNORA_HYDRADB_TEST_TOKEN")
	if uri == "" || token == "" {
		t.Skip("set WEKNORA_HYDRADB_TEST_URI and WEKNORA_HYDRADB_TEST_TOKEN")
	}
	t.Setenv("NEO4J_ENABLE", "true")
	t.Setenv("GRAPH_DATABASE_ENGINE", "hydradb")
	t.Setenv("HYDRADB_URI", uri)
	t.Setenv("HYDRADB_TOKEN", token)
	t.Setenv("HYDRADB_GRAPH", "default")
	driver, err := initHydraDBClient()
	require.NoError(t, err)
	require.NotNil(t, driver)
	t.Log("initHydraDBClient connected; graph engine is HydraDB")
	t.Cleanup(func() { require.NoError(t, driver.Close(context.Background())) })
}
