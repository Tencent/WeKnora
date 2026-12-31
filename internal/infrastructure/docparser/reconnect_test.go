package docparser

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/Tencent/WeKnora/docreader/proto"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/status"
)

type stubReconnectGRPCServer struct {
	pb.UnimplementedDocReaderServer
	markdown             string
	listEnginesUnimpl    bool
	calls                atomic.Int32
	listEnginesCallCount atomic.Int32
}

func (s *stubReconnectGRPCServer) ListEngines(
	_ context.Context, _ *pb.ListEnginesRequest,
) (*pb.ListEnginesResponse, error) {
	s.listEnginesCallCount.Add(1)
	if s.listEnginesUnimpl {
		return nil, status.Error(codes.Unimplemented, "older docreader")
	}
	return &pb.ListEnginesResponse{}, nil
}

func (s *stubReconnectGRPCServer) ReadStream(
	_ *pb.ReadRequest, stream grpc.ServerStreamingServer[pb.ReadStreamResponse],
) error {
	s.calls.Add(1)
	return stream.Send(&pb.ReadStreamResponse{
		Payload: &pb.ReadStreamResponse_Meta{
			Meta: &pb.ReadStreamMeta{MarkdownContent: s.markdown},
		},
	})
}

func startStubGRPCServer(
	t *testing.T, markdown string, listEnginesUnimpl bool,
) (string, *stubReconnectGRPCServer) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	stub := &stubReconnectGRPCServer{
		markdown:          markdown,
		listEnginesUnimpl: listEnginesUnimpl,
	}
	srv := grpc.NewServer()
	pb.RegisterDocReaderServer(srv, stub)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	return lis.Addr().String(), stub
}

func closedLocalPort(t *testing.T) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen tcp: %v", err)
	}
	addr := lis.Addr().String()
	_ = lis.Close()
	return addr
}

func TestHTTPDocumentReaderReconnectNormalizesProbesAndPreservesOnError(t *testing.T) {
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case PathListEngines:
			_, _ = w.Write([]byte(`{"engines":[]}`))
		case PathRead:
			_, _ = w.Write([]byte(`{"markdown_content":"normalized-ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	reader, err := NewHTTPDocumentReader(srv.URL)
	if err != nil {
		t.Fatalf("NewHTTPDocumentReader() = %v", err)
	}

	// Bare host:port with multiple trailing slashes is normalized and probed cleanly.
	bareHostPort := strings.TrimPrefix(srv.URL, "http://")
	if err := reader.Reconnect(bareHostPort + "///"); err != nil {
		t.Fatalf("Reconnect(bare host:port) = %v", err)
	}
	if got := reader.Addr(); got != srv.URL {
		t.Fatalf("Addr() = %q, want %q", got, srv.URL)
	}
	res, err := reader.Read(context.Background(), &types.ReadRequest{FileName: "a.txt", FileType: "txt"})
	if err != nil || res.MarkdownContent != "normalized-ok" {
		t.Fatalf("Read() after bare reconnect = (%+v, %v)", res, err)
	}

	// Empty, invalid, SSRF-blocked, 404, and unreachable targets must fail without altering current baseURL.
	badAddrs := []string{
		"",
		"   ",
		"http://",
		"https:///",
		"ftp://127.0.0.1:21",
		"http://169.254.169.254/latest",
		srv.URL + "/nonexistent",
		"http://" + closedLocalPort(t),
	}
	for _, badAddr := range badAddrs {
		if err := reader.Reconnect(badAddr); err == nil {
			t.Fatalf("Reconnect(%q) succeeded, want error", badAddr)
		}
		if got := reader.Addr(); got != srv.URL {
			t.Fatalf("Addr() mutated to %q after failed Reconnect(%q)", got, badAddr)
		}
	}
}

func TestHTTPDocumentReaderPreservesHTTPSSchemeForBareAddr(t *testing.T) {
	t.Setenv("DOCREADER_TRANSPORT", "https")
	if got := normalizeHTTPDocReaderBaseURL("docreader.example.com:8443/", defaultHTTPDocReaderScheme("")); got !=
		"https://docreader.example.com:8443" {
		t.Fatalf("env https bare normalization = %q, want https://docreader.example.com:8443", got)
	}

	t.Setenv("DOCREADER_TRANSPORT", "http")
	if got := normalizeHTTPDocReaderBaseURL(
		"docreader.example.com:8443///",
		defaultHTTPDocReaderScheme("https://current.example.com:8443"),
	); got != "https://docreader.example.com:8443" {
		t.Fatalf("active https bare normalization = %q, want https://docreader.example.com:8443", got)
	}

	// RedactDocReaderAddr strips credentials (username & password), path, query, and fragment.
	cases := map[string]string{
		"https://token@docreader.internal:8443/prefix?api_key=abc#frag": "https://docreader.internal:8443",
		"http://user:pass@127.0.0.1:8080/secret/path":                   "http://127.0.0.1:8080",
		"token@docreader:50051":                                         "docreader:50051",
		"docreader:50051":                                               "docreader:50051",
	}
	for raw, want := range cases {
		if got := RedactDocReaderAddr(raw); got != want {
			t.Fatalf("RedactDocReaderAddr(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestGRPCDocumentReaderReconnectLiveServersAndRollback(t *testing.T) {
	addr1, stub1 := startStubGRPCServer(t, "grpc-server-1", false)
	addr2, stub2 := startStubGRPCServer(t, "grpc-server-2", false)
	addrLegacy, stubLegacy := startStubGRPCServer(t, "grpc-legacy-server", true)
	deadAddr := closedLocalPort(t)

	reader, err := NewGRPCDocumentReader(addr1)
	if err != nil {
		t.Fatalf("NewGRPCDocumentReader() = %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Initial live Read hits server 1.
	res, err := reader.Read(ctx, &types.ReadRequest{FileName: "doc.pdf", FileType: "pdf"})
	if err != nil || res.MarkdownContent != "grpc-server-1" {
		t.Fatalf("initial Read() = (%+v, %v), want grpc-server-1", res, err)
	}
	if stub1.calls.Load() != 1 {
		t.Fatalf("stub1 calls = %d, want 1", stub1.calls.Load())
	}

	// Capture old ClientConn to verify failed reconnect leaves it open and successful reconnect closes it.
	reader.mu.RLock()
	conn1 := reader.conn
	reader.mu.RUnlock()
	if conn1 == nil {
		t.Fatal("expected non-nil initial ClientConn")
	}

	// Empty address, unreachable gRPC port, and bad TLS config must all fail while preserving server 1.
	if err := reader.Reconnect("   "); err == nil {
		t.Fatal("Reconnect(empty) succeeded, want error")
	}
	if err := reader.Reconnect(deadAddr); err == nil {
		t.Fatalf("Reconnect(dead port %s) succeeded, want probe error", deadAddr)
	}

	t.Setenv("GRPC_TLS_ENABLED", "true")
	t.Setenv("GRPC_TLS_CA", "/nonexistent/weknora-ca.pem")
	if err := reader.Reconnect(addr2); err == nil {
		t.Fatal("Reconnect with invalid TLS CA succeeded, want error")
	}
	if !reader.IsConnected() || reader.Addr() != addr1 {
		t.Fatalf("reader corrupted after failed reconnects: connected=%v addr=%q",
			reader.IsConnected(), reader.Addr())
	}
	res, err = reader.Read(ctx, &types.ReadRequest{FileName: "after-failed-reconnect.pdf", FileType: "pdf"})
	if err != nil || res.MarkdownContent != "grpc-server-1" {
		t.Fatalf("Read() after failed Reconnect = (%+v, %v), want live grpc-server-1", res, err)
	}
	if stub1.calls.Load() != 2 || stub2.calls.Load() != 0 {
		t.Fatalf("unexpected RPC counts after failed reconnect: stub1=%d stub2=%d",
			stub1.calls.Load(), stub2.calls.Load())
	}

	// Without SSRF_WHITELIST, Reconnect to a non-initial loopback address is blocked.
	t.Setenv("GRPC_TLS_ENABLED", "false")
	t.Setenv("GRPC_TLS_CA", "")
	if err := reader.Reconnect(addr2); err == nil {
		t.Fatal("Reconnect(addr2) to non-whitelisted loopback succeeded, want SSRF dial block")
	}

	// Valid reconnect (with loopback explicitly whitelisted for local test servers)
	// probes server 2, swaps atomically, and closes old ClientConn.
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1/32")
	t.Cleanup(func() { secutils.SetSSRFWhitelistFromRaw("") })
	if err := reader.Reconnect(addr2); err != nil {
		t.Fatalf("Reconnect(addr2) = %v", err)
	}
	if stub2.listEnginesCallCount.Load() == 0 {
		t.Fatal("expected Reconnect to probe ListEngines before swapping")
	}
	if conn1.GetState() != connectivity.Shutdown {
		t.Fatalf("old ClientConn state = %v, want Shutdown", conn1.GetState())
	}
	if !reader.IsConnected() || reader.Addr() != addr2 {
		t.Fatalf("unexpected reader state after reconnect: connected=%v addr=%q",
			reader.IsConnected(), reader.Addr())
	}
	res, err = reader.Read(ctx, &types.ReadRequest{FileName: "after-switch.pdf", FileType: "pdf"})
	if err != nil || res.MarkdownContent != "grpc-server-2" {
		t.Fatalf("Read() after Reconnect(addr2) = (%+v, %v), want grpc-server-2", res, err)
	}

	// Older docreader returning codes.Unimplemented on ListEngines is still reachable and accepted.
	if err := reader.Reconnect(addrLegacy); err != nil {
		t.Fatalf("Reconnect(legacy Unimplemented server) = %v", err)
	}
	res, err = reader.Read(ctx, &types.ReadRequest{FileName: "legacy.pdf", FileType: "pdf"})
	if err != nil || res.MarkdownContent != "grpc-legacy-server" || stubLegacy.calls.Load() != 1 {
		t.Fatalf("Read() on legacy server = (%+v, %v, calls=%d)", res, err, stubLegacy.calls.Load())
	}

	// Close clears connection state and prevents subsequent Reconnect from resurrecting or leaking a conn.
	if err := reader.Close(); err != nil {
		t.Fatalf("Close() = %v", err)
	}
	if reader.IsConnected() || reader.Addr() != "" {
		t.Fatalf("reader state not cleared after Close(): connected=%v addr=%q",
			reader.IsConnected(), reader.Addr())
	}
	if err := reader.Reconnect(addr1); err == nil {
		t.Fatal("Reconnect after Close() succeeded, want error")
	}
	if reader.IsConnected() || reader.Addr() != "" {
		t.Fatalf("reader resurrected after Close(): connected=%v addr=%q",
			reader.IsConnected(), reader.Addr())
	}
}
