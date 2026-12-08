package container

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/config"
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
// RETRIEVE_DRIVER=opensearch env-path registration block end to end,
// including recovery and keyword retrieval after a startup outage.
func TestInitRetrieveEngineRegistry_OpenSearchEnvPath(t *testing.T) {
	for _, offlineAtStartup := range []bool{false, true} {
		t.Run(fmt.Sprintf("offlineAtStartup=%v", offlineAtStartup), func(t *testing.T) {
			var healthy atomic.Bool
			var okProbes atomic.Int32
			healthy.Store(!offlineAtStartup)
			handler := osClusterHandler("opensearch", "3.3.2", true)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !healthy.Load() {
					http.Error(w, "temporarily offline", http.StatusServiceUnavailable)
					return
				}
				if strings.HasSuffix(r.URL.Path, "/_search") {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"hits":{"hits":[{"_id":"chunk-1","_score":0.95,"_source":{"chunk_id":"chunk-1","knowledge_id":"doc-1","knowledge_base_id":"kb-1","content":"recovered hit","is_enabled":true}}]}}`))
					return
				}
				if r.URL.Path == "/" {
					okProbes.Add(1)
				}
				handler(w, r)
			}))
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
			if offlineAtStartup && len(registry.GetAllRetrieveEngineServices()) != 0 {
				t.Fatal("offline OpenSearch registered during startup")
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
			name: "auth_error",
			startupHandler: func(w http.ResponseWriter, r *http.Request) {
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

			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatalf("open in-mem db: %v", err)
			}

			t.Setenv("RETRIEVE_DRIVER", "opensearch")
			t.Setenv("OPENSEARCH_ADDR", ts.URL)

			registry, err := initRetrieveEngineRegistry(db, &config.Config{}, &fakeAuditSvc{}, nil, nil)
			if err != nil {
				t.Fatalf("initRetrieveEngineRegistry: %v", err)
			}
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
				t.Errorf("expected no retry probe after permanent startup error, got %d -> %d", startupProbes, probes.Load())
			}
		})
	}
}
