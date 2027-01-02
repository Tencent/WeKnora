package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/Tencent/WeKnora/docreader/proto"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

type discoveryServer struct {
	pb.UnimplementedDocReaderServer
	calls      atomic.Int32
	entered    chan struct{}
	ready      chan struct{}
	fail       atomic.Bool
	delayFirst atomic.Bool
	failAt     atomic.Int32
}

func (s *discoveryServer) ListEngines(ctx context.Context, _ *pb.ListEnginesRequest) (*pb.ListEnginesResponse, error) {
	n := s.calls.Add(1)
	if s.fail.Load() || s.failAt.Load() == n {
		return nil, errors.New("busy")
	}
	if n == 1 {
		close(s.entered)
	}
	if !s.delayFirst.Load() || n == 1 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ready:
		}
	}
	engine := &pb.ParserEngineInfo{Name: fmt.Sprintf("remote-%d", n), Available: true}
	return &pb.ListEnginesResponse{Engines: []*pb.ParserEngineInfo{engine}}, nil
}

func newDiscoveryHandler(t *testing.T) (*SystemHandler, *discoveryServer) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &discoveryServer{entered: make(chan struct{}), ready: make(chan struct{})}
	server := grpc.NewServer()
	pb.RegisterDocReaderServer(server, s)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	reader, err := docparser.NewGRPCDocumentReader(listener.Addr().String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	return &SystemHandler{documentReader: reader}, s
}

func discoveryRequest(
	ctx context.Context, h *SystemHandler, tenant *types.Tenant, check bool,
) *httptest.ResponseRecorder {
	const path = "/api/v1/system/parser-engines"
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(types.TenantInfoContextKey.String(), tenant)
	if check {
		c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, path+"/check", strings.NewReader("{}"))
		h.CheckParserEngines(c)
	} else {
		c.Request = httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		h.ListParserEngines(c)
	}
	return w
}

func discoveryNames(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, w.Code)
	var result ListParserEnginesResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	require.Zero(t, result.Code)
	var names []string
	for _, engine := range result.Data {
		names = append(names, engine.Name)
	}
	return names
}

func TestParserEngineDiscoveryBusy(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	tenant := &types.Tenant{ID: 1}
	// The caller deadline is a safety net. Discovery must fall back before it expires.
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	start := time.Now()
	w := discoveryRequest(ctx, h, tenant, false)
	t.Logf("elapsed=%v calls=%d", time.Since(start), s.calls.Load())
	require.EqualValues(t, 1, s.calls.Load())
	require.Contains(t, discoveryNames(t, w), docparser.BuiltinEngineName)
	if ctx.Err() != nil || time.Since(start) >= 4*time.Second {
		t.Error("discovery consumed the caller deadline")
	}
	close(s.ready)
	require.Contains(t, discoveryNames(t, discoveryRequest(t.Context(), h, tenant, false)), "remote-2")
}

func TestParserEngineDiscoveryCanceledWaiter(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	tenant := &types.Tenant{ID: 1}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- discoveryRequest(ctx, h, tenant, false) }()
	select {
	case <-s.entered:
	case <-ctx.Done():
		t.Fatal("first RPC did not start")
	}
	waiter, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	discoveryRequest(waiter, h, tenant, false)
	require.ErrorIs(t, waiter.Err(), context.DeadlineExceeded)
	close(s.ready)
	select {
	case w := <-first:
		require.Contains(t, discoveryNames(t, w), "remote-1")
	case <-ctx.Done():
		t.Fatal("first client did not receive the response")
	}
	require.EqualValues(t, 1, s.calls.Load(), "overlapping requests should share one RPC")
}

func TestParserEngineDiscoveryScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second *types.Tenant
		want   string
	}{
		{"hot", &types.Tenant{ID: 1}, "remote-1"},
		{"tenant", &types.Tenant{ID: 2}, "remote-2"},
		{"config", &types.Tenant{
			ID: 1, ParserEngineConfig: &types.ParserEngineConfig{MinerUModel: "pipeline"},
		}, "remote-2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, s := newDiscoveryHandler(t)
			close(s.ready)
			a := &types.Tenant{ID: 1}
			names := func(tenant *types.Tenant) []string {
				return discoveryNames(t, discoveryRequest(t.Context(), h, tenant, false))
			}
			require.Contains(t, names(a), "remote-1")
			require.Contains(t, names(tc.second), tc.want)
			require.Contains(t, names(a), "remote-1")
		})
	}
}

func TestParserEngineDiscoveryRecovery(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	close(s.ready)
	a := &types.Tenant{ID: 1}
	s.fail.Store(true)
	names := discoveryNames(t, discoveryRequest(t.Context(), h, a, false))
	require.Contains(t, names, docparser.BuiltinEngineName)
	require.NotContains(t, names, "remote-1")
	s.fail.Store(false)
	require.Contains(t, discoveryNames(t, discoveryRequest(t.Context(), h, a, false)), "remote-2")
}

func TestParserEngineDiscoveryManualCheck(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failure=%v", fail), func(t *testing.T) {
			h, s := newDiscoveryHandler(t)
			close(s.ready)
			tenant := &types.Tenant{ID: 1}
			get := func() []string { return discoveryNames(t, discoveryRequest(t.Context(), h, tenant, false)) }
			require.Contains(t, get(), "remote-1")
			s.fail.Store(fail)
			w := discoveryRequest(t.Context(), h, tenant, true)
			require.EqualValues(t, 2, s.calls.Load())
			if fail {
				require.NotContains(t, discoveryNames(t, w), "remote-1")
				var response struct {
					Status string `json:"remote_engines_status"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
				require.Equal(t, "failed", response.Status)
				return
			}
			require.Contains(t, discoveryNames(t, w), "remote-2")
			require.Contains(t, get(), "remote-2")
		})
	}
}

func TestParserEngineDiscoveryLateResponse(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	s.delayFirst.Store(true)
	a := &types.Tenant{ID: 1}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); discoveryRequest(ctx, h, a, false) }()
	select {
	case <-s.entered:
	case <-ctx.Done():
		t.Fatal("first request did not start")
	}
	require.Contains(t, discoveryNames(t, discoveryRequest(ctx, h, a, true)), "remote-2")
	close(s.ready)
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("first request did not finish")
	}
	require.Contains(t, discoveryNames(t, discoveryRequest(ctx, h, a, false)), "remote-2")
}

func TestParserEngineDiscoveryRejectsUntrustedReconnect(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "")
	t.Setenv("SSRF_WHITELIST_EXTRA", "")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	h, s := newDiscoveryHandler(t)
	other, target := newDiscoveryHandler(t)
	close(s.ready)
	close(target.ready)
	reader := h.documentReader.(*docparser.GRPCDocumentReader)
	initial := reader.Addr()
	require.Error(t, reader.Reconnect(other.documentReader.(*docparser.GRPCDocumentReader).Addr()))
	require.Zero(t, target.calls.Load())
	require.Equal(t, initial, reader.Addr())
	w := discoveryRequest(t.Context(), h, &types.Tenant{ID: 1}, false)
	require.Contains(t, discoveryNames(t, w), "remote-1")
}

func TestParserEngineDiscoveryReconnect(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	h, s := newDiscoveryHandler(t)
	other, target := newDiscoveryHandler(t)
	close(s.ready)
	close(target.ready)
	a := &types.Tenant{ID: 1}
	get := func() []string { return discoveryNames(t, discoveryRequest(t.Context(), h, a, false)) }
	require.Contains(t, get(), "remote-1")
	addr := other.documentReader.(*docparser.GRPCDocumentReader).Addr()
	require.NoError(t, h.documentReader.Reconnect(addr))
	require.EqualValues(t, 1, target.calls.Load(), "connection probe")
	require.Contains(t, get(), "remote-2")
	require.EqualValues(t, 2, target.calls.Load(), "refresh on new server")
	require.Contains(t, get(), "remote-2")
}

// synctest advances time without network I/O or changes to production clocks.
type timedDiscoveryReader struct {
	interfaces.DocumentReader
	calls int
	fail  bool
	addr  string
}

func (r *timedDiscoveryReader) Addr() string      { return r.addr }
func (r *timedDiscoveryReader) IsConnected() bool { return true }
func (r *timedDiscoveryReader) ListEngines(context.Context, map[string]string) ([]types.ParserEngineInfo, error) {
	r.calls++
	if r.fail {
		return nil, errors.New("busy")
	}
	return []types.ParserEngineInfo{{Name: fmt.Sprintf("remote-%d", r.calls), Available: true}}, nil
}

func TestParserEngineDiscoveryAge(t *testing.T) {
	for _, tc := range []struct {
		name string
		age  time.Duration
		fail bool
		want string
	}{
		{"fresh", 5*time.Minute - time.Nanosecond, false, "remote-1"},
		{"expired", 5 * time.Minute, false, "remote-2"},
		{"stale", 24*time.Hour - time.Second, true, "remote-1"},
		{"too_old", 24 * time.Hour, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &timedDiscoveryReader{addr: "https://reader.example.org/v1"}
				h := &SystemHandler{documentReader: r}
				a := &types.Tenant{ID: 1}
				get := func() []string { return discoveryNames(t, discoveryRequest(t.Context(), h, a, false)) }
				require.Contains(t, get(), "remote-1")
				time.Sleep(tc.age)
				r.fail = tc.fail
				names := get()
				if tc.want == "" {
					require.NotContains(t, names, "remote-1")
					require.Contains(t, names, docparser.BuiltinEngineName)
				} else {
					require.Contains(t, names, tc.want)
				}
				if tc.age >= 5*time.Minute {
					require.Equal(t, 2, r.calls)
				} else {
					require.Equal(t, 1, r.calls)
				}
			})
		})
	}
}

func TestParserEngineDiscoveryReconnectRefreshFailure(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	h, s := newDiscoveryHandler(t)
	other, target := newDiscoveryHandler(t)
	close(s.ready)
	close(target.ready)
	// The first call probes the new connection. The second discovers tenant capabilities.
	target.failAt.Store(2)
	addr := other.documentReader.(*docparser.GRPCDocumentReader).Addr()
	tenant := &types.Tenant{ID: 1}
	require.Contains(t, discoveryNames(t, discoveryRequest(t.Context(), h, tenant, false)), "remote-1")
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set(types.TenantInfoContextKey.String(), tenant)
	ctx := context.WithValue(t.Context(), types.SystemAdminContextKey, true)
	body := strings.NewReader(fmt.Sprintf(`{"addr":%q}`, addr))
	c.Request = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/system/docreader/reconnect", body)
	h.ReconnectDocReader(c)
	require.EqualValues(t, 2, target.calls.Load(), w.Body.String())
	require.NotContains(t, discoveryNames(t, w), "remote-1")
	var response struct {
		Connected bool   `json:"connected"`
		Status    string `json:"remote_engines_status"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.True(t, response.Connected)
	require.Equal(t, "failed", response.Status)
}

func TestParserEngineDiscoveryTransport(t *testing.T) {
	r := &timedDiscoveryReader{addr: "http://reader.example.org/Api"}
	h := &SystemHandler{documentReader: r}
	a := &types.Tenant{ID: 1}
	get := func() []string { return discoveryNames(t, discoveryRequest(t.Context(), h, a, false)) }
	require.Contains(t, get(), "remote-1")
	r.addr = "https://reader.example.org/Api"
	require.Contains(t, get(), "remote-2")
	r.addr = "https://reader.example.org/api"
	require.Contains(t, get(), "remote-3")
	require.Contains(t, get(), "remote-3")
}

func TestParserEngineDiscoveryConcurrent(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	tenant := &types.Tenant{ID: 1}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	responses := make(chan *httptest.ResponseRecorder, 4)
	for range cap(responses) {
		go func() { responses <- discoveryRequest(ctx, h, tenant, false) }()
	}
	select {
	case <-s.entered:
	case <-ctx.Done():
		t.Fatal("no RPC received")
	}
	close(s.ready)
	for range cap(responses) {
		select {
		case w := <-responses:
			require.Contains(t, discoveryNames(t, w), "remote-1")
		case <-ctx.Done():
			t.Fatal("concurrent requests did not finish")
		}
	}
	require.EqualValues(t, 1, s.calls.Load())
}

func TestParserEngineDiscoveryHTTP(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/list-engines" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"engines":[{"name":"http-test","available":true}]}`))
	}))
	defer server.Close()
	reader, err := docparser.NewHTTPDocumentReader(server.URL)
	require.NoError(t, err)
	h := &SystemHandler{documentReader: reader}
	for range 2 {
		w := discoveryRequest(t.Context(), h, &types.Tenant{ID: 1}, false)
		require.Contains(t, discoveryNames(t, w), "http-test")
	}
	require.EqualValues(t, 1, calls.Load())
}

func TestParserEngineDiscoveryCloud(t *testing.T) {
	reader, err := docparser.NewWeKnoraCloudSignedDocumentReader("test", "test")
	require.NoError(t, err)
	h := &SystemHandler{documentReader: reader}
	w := discoveryRequest(t.Context(), h, &types.Tenant{ID: 1}, false)
	require.Contains(t, discoveryNames(t, w), docparser.WeKnoraCloudEngineName)
	require.Empty(t, h.discoveryCache().entries)
}

func TestParserEngineDiscoveryBounded(t *testing.T) {
	d := &engineDiscovery{}
	for i := range discoveryCapacity + 1 {
		d.store(fmt.Sprint(i), uint64(i), engineList{})
	}
	require.Len(t, d.entries, discoveryCapacity)
}

func TestParserEngineDiscoveryRejectsUnsafeCheckBeforeRPC(t *testing.T) {
	h, s := newDiscoveryHandler(t)
	close(s.ready)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	body := strings.NewReader(`{"mineru_endpoint":"http://[::1]:8080"}`)
	const path = "/api/v1/system/parser-engines/check"
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, body)
	h.CheckParserEngines(c)
	require.Equal(t, http.StatusBadRequest, w.Code)
	require.Zero(t, s.calls.Load())
	require.Nil(t, h.discovery.Load())
}

type recordingDiscoveryReader struct {
	timedDiscoveryReader
	sent map[string]string
}

func (r *recordingDiscoveryReader) ListEngines(
	ctx context.Context, overrides map[string]string,
) ([]types.ParserEngineInfo, error) {
	r.sent = overrides
	return r.timedDiscoveryReader.ListEngines(ctx, overrides)
}

func TestParserEngineDiscoveryFiltersRemoteOverrides(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	c.Set(types.TenantInfoContextKey.String(), &types.Tenant{ID: 1})
	r := &recordingDiscoveryReader{}
	r.addr = strings.TrimRight(providers.WeKnoraCloudBaseURL, "/") + "/api/v1/doc/reader"
	h := &SystemHandler{documentReader: r}
	overrides := map[string]string{
		"docreader_addr":           r.addr,
		"weknoracloud_app_id":      "test-app",
		"mineru_api_key":           "test-mineru",
		"mineru_server_api_key":    "test-server",
		"paddleocr_vl_cloud_token": "test-paddle",
	}
	for _, force := range []bool{false, true} {
		require.Equal(t, "ok", h.discoverEngines(c, r, overrides, force).status)
		require.Equal(t, map[string]string{"docreader_addr": r.addr, "weknoracloud_app_id": "test-app"}, r.sent)
		require.Len(t, overrides, 5, "local registry still needs the original configuration")
	}
	delete(overrides, "docreader_addr")
	r.addr = "localhost:50051"
	require.Equal(t, "ok", h.discoverEngines(c, r, overrides, true).status)
	require.Equal(t, overrides, r.sent)
}
