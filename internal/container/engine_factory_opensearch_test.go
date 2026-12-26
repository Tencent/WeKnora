package container

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/handler"
	"github.com/Tencent/WeKnora/internal/middleware"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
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

func openSearchTestDB(t *testing.T, addr string) *gorm.DB {
	t.Helper()
	t.Setenv("RETRIEVE_DRIVER", "opensearch")
	t.Setenv("OPENSEARCH_ADDR", addr)
	t.Setenv("OPENSEARCH_INDEX", "recovery")
	t.Setenv("OPENSEARCH_USERNAME", "")
	t.Setenv("OPENSEARCH_PASSWORD", "")
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&types.VectorStore{}))
	return db
}

func openSearchTestRegistry(t *testing.T, addr string) interfaces.RetrieveEngineRegistry {
	t.Helper()
	db := openSearchTestDB(t, addr)
	registry, err := initRetrieveEngineRegistry(db, &config.Config{}, &fakeAuditSvc{}, nil, nil)
	require.NoError(t, err)
	return registry
}

// TestInitRetrieveEngineRegistry_OpenSearchEnvPath exercises the
// RETRIEVE_DRIVER=opensearch env-path registration block end to end,
// including recovery and keyword retrieval after a startup outage.
func TestInitRetrieveEngineRegistry_OpenSearchEnvPath(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("startupStatus=%d", status), func(t *testing.T) {
			var healthy atomic.Bool
			var okProbes atomic.Int32
			healthy.Store(status == http.StatusOK)
			handler := osClusterHandler("opensearch", "3.3.2", true)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !healthy.Load() {
					if status == http.StatusTooManyRequests {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						_, _ = w.Write([]byte(`{"error":{"type":"knn_circuit_breaker_exception"},"status":429}`))
					} else {
						http.Error(w, "temporarily offline", status)
					}
					return
				}
				if strings.HasSuffix(r.URL.Path, "/_search") {
					writeOpenSearchHit(w)
					return
				}
				if r.URL.Path == "/" {
					okProbes.Add(1)
				}
				handler(w, r)
			}))
			defer ts.Close()

			registry := openSearchTestRegistry(t, ts.URL)
			if status != http.StatusOK {
				require.Empty(t, registry.GetAllRetrieveEngineServices())
			}

			healthy.Store(true)
			ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{})

			const callers = 6
			engines := make([]*retriever.CompositeRetrieveEngine, callers)
			errs := make([]error, callers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for i := range callers {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-start
					engines[idx], errs[idx] = retriever.CreateRetrieveEngineForKB(ctx, registry, nil, 1, nil)
				}(i)
			}
			close(start)
			wg.Wait()

			for i, err := range errs {
				if err != nil {
					t.Fatalf("caller %d CreateRetrieveEngineForKB failed: %v", i, err)
				}
			}
			if got := okProbes.Load(); got != 1 {
				t.Errorf("expected 1 successful cluster probe across startup/recovery, got %d", got)
			}

			results, err := engines[0].Retrieve(ctx, []types.RetrieveParams{{
				Query:            "recovered",
				KnowledgeBaseIDs: []string{"kb-1"},
				TopK:             5,
				RetrieverType:    types.KeywordsRetrieverType,
			}})
			if err != nil {
				t.Fatalf("Retrieve through recovered OpenSearch engine failed: %v", err)
			}
			if len(results) != 1 || len(results[0].Results) != 1 || results[0].Results[0].ChunkID != "chunk-1" {
				t.Fatalf("unexpected retrieve results: %+v", results)
			}
		})
	}
}

func TestInitRetrieveEngineRegistry_OpenSearchPermanentStartupErrorNotRetried(t *testing.T) {
	cases := []struct {
		name           string
		startupHandler http.HandlerFunc
	}{
		{
			name:           "unsupported_distribution",
			startupHandler: osClusterHandler("elasticsearch", "8.10.4", true),
		},
		{
			name:           "missing_plugin",
			startupHandler: osClusterHandler("opensearch", "3.3.2", false),
		},
		{
			name: "auth_error",
			startupHandler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"type":"security_exception","reason":"unauthorized"},"status":401}`))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var validCluster atomic.Bool
			var probes atomic.Int32
			osHandler := osClusterHandler("opensearch", "3.3.2", true)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					probes.Add(1)
				}
				if validCluster.Load() {
					osHandler(w, r)
					return
				}
				tc.startupHandler(w, r)
			}))
			defer ts.Close()

			registry := openSearchTestRegistry(t, ts.URL)
			startupProbes := probes.Load()
			if startupProbes == 0 {
				t.Fatal("expected startup probe to run")
			}

			validCluster.Store(true)
			ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{})
			if _, err := retriever.CreateRetrieveEngineForKB(ctx, registry, nil, 1, nil); err == nil {
				t.Fatal("non-transient startup error must not register a lookup retry hook")
			}
			if probes.Load() != startupProbes {
				t.Errorf("unexpected retry after permanent error: probes %d -> %d", startupProbes, probes.Load())
			}
		})
	}
}

func TestDefaultOpenSearchClientFailures(t *testing.T) {
	const kind = types.OpenSearchRetrieverEngineType

	t.Run("invalid URL", func(t *testing.T) {
		for _, addr := range []string{"http://localhost:badport", "localhost:9200", "http://localhost:65536"} {
			reg := openSearchTestRegistry(t, addr)
			_, err := reg.GetRetrieveEngineService(kind)
			require.ErrorContains(t, err, "not found", addr)
		}
	})

	t.Run("temporary DNS failure", func(t *testing.T) {
		// No outside DNS or HTTP traffic. The lookup fails in client creation,
		// before NewRepository can probe the cluster.
		t.Setenv("SSRF_DNS_WHITELIST_ONLY", "false")
		prev := net.DefaultResolver
		t.Cleanup(func() { net.DefaultResolver = prev })
		var queries atomic.Int32
		net.DefaultResolver = &net.Resolver{
			PreferGo: true,
			Dial: func(context.Context, string, string) (net.Conn, error) {
				queries.Add(1)
				return nil, &net.DNSError{Err: "temporary failure", IsTemporary: true}
			},
		}
		reg := openSearchTestRegistry(t, "https://search.example.test")
		startup := queries.Load()
		require.Positive(t, startup)
		_, err := reg.GetRetrieveEngineService(kind)
		require.ErrorIs(t, err, retriever.ErrVectorStoreUnavailable)
		require.Greater(t, queries.Load(), startup)
	})
}

func TestDefaultOpenSearchStopsRetryingOnAuthFailure(t *testing.T) {
	var probes atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if probes.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"knn_circuit_breaker_exception"},"status":429}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"type":"security_exception","reason":"unauthorized"},"status":401}`))
	}))
	defer ts.Close()
	reg := openSearchTestRegistry(t, ts.URL)
	_, err := reg.GetRetrieveEngineService(types.OpenSearchRetrieverEngineType)
	require.ErrorIs(t, err, retriever.ErrVectorStoreUnavailable)
	_, err = reg.GetRetrieveEngineService(types.OpenSearchRetrieverEngineType)
	require.ErrorContains(t, err, "not found")
	require.EqualValues(t, 2, probes.Load())
}

func writeOpenSearchHit(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"hits":{"hits":[{"_id":"chunk-1","_score":1,"_source":{` +
		`"chunk_id":"chunk-1","knowledge_id":"doc-1","knowledge_base_id":"kb-1","is_enabled":true}}]}}`))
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
			writeOpenSearchHit(w)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	db := openSearchTestDB(t, server.URL)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}))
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
	assertUnavailable := func() {
		t.Helper()
		response := search()
		require.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
		require.JSONEq(t, `{"success":false,"error":{"code":2201,"message":"vector store is currently unavailable",
			"details":null}}`, response.Body.String())
	}
	assertUnavailable()
	require.Greater(t, failedProbes.Load(), startupProbes, "a lookup during the outage must retry")
	available.Store(true)
	assertUnavailable()
	require.Zero(t, successfulProbes.Load(), "no probes during the first backoff")

	// The HTTP server uses real sockets. Exact retry boundaries use a virtual
	// clock in TestEnvEngineRetryThrottlesFailedLookups.
	time.Sleep(2 * time.Second)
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
	require.EqualValues(t, 1, successfulProbes.Load(), "concurrent searches must reuse one successful initialization")
}
