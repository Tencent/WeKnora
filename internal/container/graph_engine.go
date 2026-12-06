package container

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	hydradbRepo "github.com/Tencent/WeKnora/internal/application/repository/retriever/hydradb"
	neo4jRepo "github.com/Tencent/WeKnora/internal/application/repository/retriever/neo4j"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
	"go.uber.org/dig"
)

const (
	graphEngineNeo4j   = "neo4j"
	graphEngineHydraDB = "hydradb"
	// hydradbBoltUser is not a credential. HydraDB accepts any non-empty username
	// and checks the bearer token passed as the password.
	hydradbBoltUser = "hydradb"
)

func selectedGraphEngine() (string, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GRAPH_DATABASE_ENGINE"))) {
	case "", graphEngineNeo4j:
		return graphEngineNeo4j, nil
	case graphEngineHydraDB:
		return graphEngineHydraDB, nil
	default:
		return "", fmt.Errorf("unsupported GRAPH_DATABASE_ENGINE %q", os.Getenv("GRAPH_DATABASE_ENGINE"))
	}
}

func provideGraphRepositories(c *dig.Container) error {
	engine, err := selectedGraphEngine()
	if err != nil {
		return err
	}
	if engine == graphEngineHydraDB {
		if err := c.Provide(hydradbRepo.NewHydraDBRepository); err != nil {
			return err
		}
		return c.Provide(hydradbRepo.NewGraphSearchRepository)
	}
	if err := c.Provide(neo4jRepo.NewNeo4jRepository); err != nil {
		return err
	}
	return c.Provide(neo4jRepo.NewGraphSearchRepository)
}

func initGraphDriver() (neo4j.Driver, error) {
	engine, err := selectedGraphEngine()
	if err != nil {
		return nil, err
	}
	if engine == graphEngineHydraDB {
		return initHydraDBClient()
	}
	return initNeo4jClient()
}

func initHydraDBClient() (neo4j.Driver, error) {
	ctx := context.Background()
	if strings.ToLower(os.Getenv("NEO4J_ENABLE")) != "true" {
		logger.Debugf(ctx, "NOT SUPPORT RETRIEVE GRAPH")
		return nil, nil
	}
	uri := strings.TrimSpace(os.Getenv("HYDRADB_URI"))
	token := os.Getenv("HYDRADB_TOKEN")
	if uri == "" || token == "" {
		return nil, fmt.Errorf("HYDRADB_URI and HYDRADB_TOKEN are required when GRAPH_DATABASE_ENGINE=hydradb")
	}
	graph := strings.TrimSpace(os.Getenv("HYDRADB_GRAPH"))
	if graph == "" {
		graph = "default"
	}

	maxRetries := 30
	retryInterval := 2 * time.Second
	var driver neo4j.Driver
	var err error
	for attempt := 1; attempt <= maxRetries; attempt++ {
		driver, err = neo4j.NewDriver(uri, neo4j.BasicAuth(hydradbBoltUser, token, ""))
		if err != nil {
			logger.Warnf(ctx, "Failed to create HydraDB driver (attempt %d/%d): %v", attempt, maxRetries, err)
			time.Sleep(retryInterval)
			continue
		}
		err = driver.VerifyConnectivity(ctx)
		if err == nil {
			err = verifyHydraDBGraph(ctx, driver, graph)
		}
		if err == nil {
			logger.Infof(ctx, "Connected to HydraDB graph %s at %s", graph, uri)
			if attempt > 1 {
				logger.Infof(ctx, "Successfully connected to HydraDB after %d attempts", attempt)
			}
			return driver, nil
		}
		logger.Warnf(ctx, "Failed to verify HydraDB connectivity (attempt %d/%d): %v", attempt, maxRetries, err)
		_ = driver.Close(ctx)
		time.Sleep(retryInterval)
	}
	return nil, fmt.Errorf("failed to connect to HydraDB after %d attempts: %w", maxRetries, err)
}

func verifyHydraDBGraph(ctx context.Context, driver neo4j.Driver, graph string) (err error) {
	session := driver.NewSession(ctx, neo4j.SessionConfig{DatabaseName: graph})
	defer func() {
		if closeErr := session.Close(ctx); err == nil {
			err = closeErr
		}
	}()
	result, err := session.Run(ctx, "MATCH (n:Entity) RETURN n.id AS id LIMIT 1", nil)
	if err != nil {
		return err
	}
	_, err = result.Consume(ctx)
	return err
}
