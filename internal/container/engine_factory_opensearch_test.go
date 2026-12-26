package container

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
)

// osClusterHandler simulates an OpenSearch cluster for the driver's
// construction probe: GET / (version) + /_cat/plugins (k-NN on every node).
func osClusterHandler(distribution, number string, knnInstalled bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/_cat/plugins" {
			if knnInstalled {
				_, _ = w.Write([]byte(`[{"name":"node-1","component":"opensearch-knn"}]`))
			} else {
				_, _ = w.Write([]byte(`[{"name":"node-1","component":"opensearch-sql"}]`))
			}
			return
		}
		_, _ = w.Write([]byte(`{"version":{"distribution":"` + distribution + `","number":"` + number + `"}}`))
	}
}

func TestCreateOpenSearchEngine_WiresClientAndRepo(t *testing.T) {
	ts := httptest.NewServer(osClusterHandler("opensearch", "3.3.2", true))
	defer ts.Close()

	store := types.VectorStore{
		ID:               "", // env-style (no index prefix)
		EngineType:       types.OpenSearchRetrieverEngineType,
		ConnectionConfig: types.ConnectionConfig{Addr: ts.URL},
	}
	svc, err := createOpenSearchEngine(context.Background(), store, nil)
	if err != nil {
		t.Fatalf("createOpenSearchEngine: %v", err)
	}
	if svc == nil {
		t.Fatal("want non-nil engine service")
	}
	if svc.EngineType() != types.OpenSearchRetrieverEngineType {
		t.Errorf("engine type: want opensearch, got %s", svc.EngineType())
	}
}

func TestCreateOpenSearchEngine_RejectsBadCluster(t *testing.T) {
	// Elasticsearch distribution must be rejected at construction.
	ts := httptest.NewServer(osClusterHandler("elasticsearch", "8.10.4", true))
	defer ts.Close()
	_, err := createOpenSearchEngine(context.Background(),
		types.VectorStore{EngineType: types.OpenSearchRetrieverEngineType,
			ConnectionConfig: types.ConnectionConfig{Addr: ts.URL}}, nil)
	if err == nil {
		t.Error("elasticsearch cluster should be rejected at engine creation")
	}
}

func TestCreateEngineServiceFromStore_OpenSearchCaseReached(t *testing.T) {
	ts := httptest.NewServer(osClusterHandler("opensearch", "2.11.0", true))
	defer ts.Close()
	svc, err := createEngineServiceFromStore(context.Background(),
		types.VectorStore{EngineType: types.OpenSearchRetrieverEngineType,
			ConnectionConfig: types.ConnectionConfig{Addr: ts.URL}},
		nil, &config.Config{}, nil)
	if err != nil {
		t.Fatalf("createEngineServiceFromStore (opensearch case): %v", err)
	}
	if svc == nil || svc.EngineType() != types.OpenSearchRetrieverEngineType {
		t.Errorf("opensearch case not wired correctly: %v", svc)
	}
}

// TestInitRetrieveEngineRegistry_OpenSearchEnvPath exercises the
// RETRIEVE_DRIVER=opensearch env-path registration block end to end.
func TestInitRetrieveEngineRegistry_OpenSearchEnvPath(t *testing.T) {
	ts := httptest.NewServer(osClusterHandler("opensearch", "3.3.2", true))
	defer ts.Close()

	// In-memory DB: the vector_stores table is absent, so loadDBStores logs
	// and returns (non-fatal) — only the env-path block matters here.
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-mem db: %v", err)
	}

	t.Setenv("RETRIEVE_DRIVER", "opensearch")
	t.Setenv("OPENSEARCH_ADDR", ts.URL)

	// nil store repository and engine factory: this exercises the env-driver
	// path, which never rebuilds a database-backed store.
	registry, err := initRetrieveEngineRegistry(db, &config.Config{}, &fakeAuditSvc{}, nil, nil)
	if err != nil {
		t.Fatalf("initRetrieveEngineRegistry: %v", err)
	}
	if _, err := registry.GetRetrieveEngineService(types.OpenSearchRetrieverEngineType); err != nil {
		t.Errorf("opensearch engine not registered via env path: %v", err)
	}
}

func TestDefaultOpenSearchRecoversAfterStartupFailure(t *testing.T) {
	var available atomic.Bool
	var failedProbes, successfulProbes atomic.Int32
	cluster := osClusterHandler("opensearch", "3.3.2", true)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !available.Load() {
			failedProbes.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(
				`{"error":{"type":"master_not_discovered_exception","reason":"starting"},"status":503}`,
			))
			return
		}
		switch r.URL.Path {
		case "/":
			successfulProbes.Add(1)
			cluster.ServeHTTP(w, r)
		case "/_cat/plugins":
			cluster.ServeHTTP(w, r)
		case "/recovery_*/_search":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"hits":{"hits":[{"_id":"chunk-1","_score":1,"_source":{` +
				`"chunk_id":"chunk-1","knowledge_id":"doc-1","knowledge_base_id":"kb-1","is_enabled":true}}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("RETRIEVE_DRIVER", "opensearch")
	t.Setenv("OPENSEARCH_ADDR", server.URL)
	t.Setenv("OPENSEARCH_INDEX", "recovery")
	t.Setenv("OPENSEARCH_USERNAME", "")
	t.Setenv("OPENSEARCH_PASSWORD", "")

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.VectorStore{}, &types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}))
	require.NoError(t, db.Create(&types.KnowledgeBase{
		ID: "kb-1", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true},
	}).Error)
	require.NoError(t, db.Create(&types.Knowledge{
		ID: "doc-1", TenantID: 1, KnowledgeBaseID: "kb-1", ParseStatus: types.ParseStatusCompleted,
	}).Error)
	require.NoError(t, db.Create(&types.Chunk{
		ID: "chunk-1", SeqID: 1, TenantID: 1, KnowledgeBaseID: "kb-1", KnowledgeID: "doc-1",
		ChunkType: types.ChunkTypeText, Content: "Recovered search result", IsEnabled: true,
	}).Error)

	cfg := &config.Config{}
	registry, err := initRetrieveEngineRegistry(db, cfg, &fakeAuditSvc{}, nil, nil)
	require.NoError(t, err)
	startupProbes := failedProbes.Load()
	require.Positive(t, startupProbes, "startup must have attempted to reach OpenSearch")
	kbService := service.NewKnowledgeBaseService(
		repository.NewKnowledgeBaseRepository(db),
		repository.NewKnowledgeRepository(db),
		repository.NewChunkRepository(db),
		nil, nil, nil, registry, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	kbHandler := handler.NewKnowledgeBaseHandler(cfg, kbService, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	router := gin.New()
	router.Use(middleware.ErrorHandler())
	router.POST("/api/v1/knowledge-bases/:id/hybrid-search", kbHandler.HybridSearch)
	search := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge-bases/kb-1/hybrid-search",
			strings.NewReader(`{"query_text":"recovered","disable_vector_match":true}`))
		req.Header.Set("Content-Type", "application/json")
		ctx := context.WithValue(req.Context(), types.TenantIDContextKey, uint64(1))
		ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1})
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req.WithContext(ctx))
		return response
	}
	unavailable := search()
	require.NotEqual(t, http.StatusOK, unavailable.Code, unavailable.Body.String())

	available.Store(true)
	const searches = 8
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, searches)
	for range searches {
		go func() {
			<-start
			responses <- search()
		}()
	}
	close(start)
	var recovered [searches]*httptest.ResponseRecorder
	for i := range recovered {
		recovered[i] = <-responses
	}
	for _, response := range recovered {
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		require.Contains(t, response.Body.String(), "Recovered search result")
	}
	require.Greater(t, failedProbes.Load(), startupProbes, "a lookup during the outage must retry")
	require.Contains(t, unavailable.Body.String(), "vector store is currently unavailable")
	require.EqualValues(t, 1, successfulProbes.Load(), "concurrent searches must reuse one successful initialization")
}
