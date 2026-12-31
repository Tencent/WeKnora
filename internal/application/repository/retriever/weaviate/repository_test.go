package weaviate

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	sdk "github.com/weaviate/weaviate-go-client/v5/weaviate"
	"github.com/weaviate/weaviate/entities/models"
	pb "github.com/weaviate/weaviate/grpc/generated/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// weaviateErrorBody is how Weaviate words a refused schema request.
func weaviateErrorBody(message string) string {
	body, _ := json.Marshal(map[string]any{"error": []any{map[string]any{"message": message}}})
	return string(body)
}

// schemaTestServer stands in for Weaviate's schema API. A class exists once a
// create has been answered with 200; probe runs before every existence check.
type schemaTestServer struct {
	mu      sync.Mutex
	exists  bool
	probes  int
	creates int
	probe   func()
	create  func(attempt int) (int, string)
}

func (s *schemaTestServer) repository(t *testing.T) *weaviateRepository {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/schema/"):
			// Answer from the state the worker found on arrival, before the
			// barrier releases the race. Sampling after it instead lets the
			// winner's create turn into an "already exists" answer for whoever
			// the scheduler runs last, so that worker skips the create
			// entirely and fewer than `workers` creates ever reach the server.
			s.mu.Lock()
			s.probes++
			exists := s.exists
			s.mu.Unlock()
			if s.probe != nil {
				s.probe()
			}
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(`{"class":"Weknora_embeddings_1024"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schema":
			s.mu.Lock()
			s.creates++
			code, body := s.create(s.creates)
			if code == http.StatusOK {
				s.exists = true
			}
			s.mu.Unlock()
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		case r.URL.Path == "/v1/meta":
			_, _ = w.Write([]byte(`{"version":"1.37.3"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	client, err := sdk.NewClient(sdk.Config{Scheme: "http", Host: strings.TrimPrefix(server.URL, "http://")})
	require.NoError(t, err)
	return &weaviateRepository{client: client, collectionBaseName: "Weknora_embeddings"}
}

// The first batches written at a new dimension are saved by several workers at
// once, and each may find the class missing before any has created it. Only
// one create wins. Weaviate refuses the others with 422, in one of two wordings
// depending on whether they lose before or inside the Raft apply; neither may
// fail their writes. The barrier makes every worker see the class as missing,
// so the race happens every run.
func TestEnsureCollectionToleratesConcurrentCreation(t *testing.T) {
	const workers = 8
	var arrived atomic.Int32
	allProbed := make(chan struct{})
	server := &schemaTestServer{
		probe: func() {
			n := arrived.Add(1)
			if n == workers {
				close(allProbed)
			}
			if n > workers {
				return // a loser looking again after its 422
			}
			select {
			case <-allProbed:
			case <-time.After(5 * time.Second):
				t.Error("not every worker probed the class")
			}
		},
		create: func(attempt int) (int, string) {
			switch {
			case attempt == 1:
				return http.StatusOK, `{"class":"Weknora_embeddings_1024"}`
			case attempt%2 == 0:
				return http.StatusUnprocessableEntity,
					weaviateErrorBody("updating schema: TYPE_ADD_CLASS: class already exists")
			default:
				return http.StatusUnprocessableEntity,
					weaviateErrorBody("class name Weknora_embeddings_1024 already exists")
			}
		},
	}
	repo := server.repository(t)

	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- repo.ensureCollection(context.Background(), 1024)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err, "a worker lost the creation race")
	}
	assert.Equal(t, workers, server.creates, "every worker should have attempted the create")
	_, ok := repo.initializedCollections.Load(1024)
	assert.True(t, ok, "dimension 1024 should be marked initialized")
}

// A 422 for any other reason leaves the class missing, so the write must fail
// rather than be recorded as initialized.
func TestEnsureCollectionFailsWhenTheCreateIsRejected(t *testing.T) {
	server := &schemaTestServer{create: func(int) (int, string) {
		return http.StatusUnprocessableEntity, weaviateErrorBody("invalid property: data type not supported")
	}}
	repo := server.repository(t)

	require.ErrorContains(t, repo.ensureCollection(context.Background(), 1024), "failed to create collection")
	assert.Equal(t, 2, server.probes, "the class should be looked up again after the 422")
	_, ok := repo.initializedCollections.Load(1024)
	assert.False(t, ok)
}

// Only a 422 means the create was refused; anything else is reported as it is.
func TestEnsureCollectionDoesNotRecheckOtherFailures(t *testing.T) {
	server := &schemaTestServer{create: func(int) (int, string) {
		return http.StatusInternalServerError, weaviateErrorBody("disk full")
	}}
	repo := server.repository(t)

	require.Error(t, repo.ensureCollection(context.Background(), 1024))
	assert.Equal(t, 1, server.probes)
}

func TestGRPCTargetHonorsDialPolicy(t *testing.T) {
	t.Setenv("SSRF_DNS_WHITELIST_ONLY", "true")
	utils.SetSSRFWhitelistFromRaw("weaviate")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	for _, addr := range []string{"", "127.0.0.1:8080", "other.example:50051", "weaviate:"} {
		_, err := grpcTarget(t.Context(), addr)
		require.Error(t, err, addr)
	}
	got, err := grpcTarget(t.Context(), "weaviate:50051")
	require.NoError(t, err)
	require.Equal(t, "weaviate:50051", got)
}

type batchServer struct {
	pb.UnimplementedWeaviateServer
	t *testing.T
}

func (s batchServer) BatchObjects(ctx context.Context, req *pb.BatchObjectsRequest) (*pb.BatchObjectsReply, error) {
	assert.Equal(s.t, []string{"Bearer test-key"}, metadata.ValueFromIncomingContext(ctx, "authorization"))
	assert.Len(s.t, req.Objects, 1)
	return &pb.BatchObjectsReply{}, nil
}

func TestWeaviateClientAuthenticatesHTTPAndGRPC(t *testing.T) {
	t.Setenv("SSRF_DNS_WHITELIST_ONLY", "true")
	utils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	meta := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer test-key", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"1.32.0"}`))
	}))
	defer meta.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	server := grpc.NewServer()
	pb.RegisterWeaviateServer(server, batchServer{t: t})
	go func() { _ = server.Serve(listener) }()
	defer server.Stop()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	config := types.ConnectionConfig{
		Host: strings.TrimPrefix(meta.URL, "http://"), GrpcAddress: listener.Addr().String(), APIKey: "test-key",
	}
	for _, env := range []bool{false, true} {
		build := func() (*sdk.Client, error) { return NewClient(ctx, config) }
		if env {
			t.Setenv("SSRF_DNS_WHITELIST_ONLY", "false")
			utils.SetSSRFWhitelistFromRaw("searxng,minio")
			t.Setenv("WEAVIATE_HOST", config.Host)
			t.Setenv("WEAVIATE_GRPC_ADDRESS", config.GrpcAddress)
			t.Setenv("WEAVIATE_SCHEME", "http")
			t.Setenv("WEAVIATE_AUTH_ENABLED", "true")
			t.Setenv("WEAVIATE_API_KEY", config.APIKey)
			_, err := NewClient(ctx, config)
			require.Error(t, err, "a private environment endpoint must stay unavailable to custom stores")
			build = NewEnvClient
		}
		client, err := build()
		require.NoError(t, err)
		info, err := client.Misc().MetaGetter().Do(ctx)
		require.NoError(t, err)
		require.Equal(t, "1.32.0", info.Version)
		result, err := client.Batch().ObjectsBatcher().WithObjects(&models.Object{
			Class: "Sample", Properties: map[string]any{"title": "test"},
		}).Do(ctx)
		require.NoError(t, err)
		require.Len(t, result, 1)
	}
}
