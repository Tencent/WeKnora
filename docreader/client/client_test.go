package client

import (
	"context"
	"log"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/docreader/proto"
	"google.golang.org/grpc/resolver"
)

func TestNewClientDoesNotChangeGlobalGRPCResolver(t *testing.T) {
	previous := resolver.GetDefaultScheme()
	resolver.SetDefaultScheme("passthrough")
	t.Cleanup(func() { resolver.SetDefaultScheme(previous) })

	client, err := NewClientWithAuth("127.0.0.1:1", &AuthConfig{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if got := resolver.GetDefaultScheme(); got != "passthrough" {
		t.Fatalf("DocReader changed global gRPC resolver to %q", got)
	}
}

func init() {
	log.SetOutput(os.Stdout)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.Lshortfile)
	log.Println("INFO: Initializing DocReader client tests")
}

func requireLiveDocReaderClient(t *testing.T) *Client {
	t.Helper()

	client, err := NewClient("localhost:50051")
	if err != nil {
		t.Fatalf("Failed to create client: %v", err)
	}
	t.Cleanup(func() { client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.ListEngines(ctx, &proto.ListEnginesRequest{}); err != nil {
		if os.Getenv("DOCREADER_REQUIRE_LIVE_TESTS") == "true" {
			t.Fatalf("DocReader gRPC integration check failed: %v", err)
		}
		t.Skipf("DocReader gRPC server not available at localhost:50051: %v", err)
	}

	return client
}

func TestReadURL(t *testing.T) {
	client := requireLiveDocReaderClient(t)
	client.SetDebug(true)

	startTime := time.Now()
	resp, err := client.Read(
		context.Background(),
		&proto.ReadRequest{
			Url:   "https://example.com",
			Title: "test",
		},
	)
	log.Printf("INFO: Read(URL) completed in %v", time.Since(startTime))

	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if resp.Error != "" {
		t.Fatalf("Read returned error: %s", resp.Error)
	}
	if resp.MarkdownContent == "" {
		t.Error("Expected non-empty markdown content")
	}
	log.Printf("INFO: content_len=%d, images=%d", len(resp.MarkdownContent), len(resp.ImageRefs))
}

func TestReadFile(t *testing.T) {
	client := requireLiveDocReaderClient(t)
	client.SetDebug(true)

	fileContent, err := os.ReadFile("../testdata/test.md")
	if err != nil {
		t.Fatalf("Failed to read test file: %v", err)
	}

	startTime := time.Now()
	resp, err := client.Read(
		context.Background(),
		&proto.ReadRequest{
			FileContent: fileContent,
			FileName:    "test.md",
			FileType:    "md",
		},
	)
	log.Printf("INFO: Read(file) completed in %v", time.Since(startTime))

	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if resp.Error != "" {
		t.Fatalf("Read returned error: %s", resp.Error)
	}
	if resp.MarkdownContent == "" {
		t.Error("Expected non-empty markdown content")
	}

	imageRefs := GetImageRefsFromResponse(resp)
	log.Printf("INFO: content_len=%d, images=%d", len(resp.MarkdownContent), len(imageRefs))
}

func TestBundledTokenIsBoundToDocReaderAddress(t *testing.T) {
	path := t.TempDir() + "/token"
	t.Setenv("DOCREADER_BUNDLED_TOKEN_FILE", path)
	t.Setenv("GRPC_AUTH_TOKEN", "")
	if _, err := LoadAuthConfigForAddress("docreader:50051"); err == nil {
		t.Fatal("missing token must fail closed")
	}
	if err := os.WriteFile(path, []byte("private-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]string{
		"docreader:50051":       "private-token",
		"another.example:50051": "",
		"docreader:50052":       "",
	} {
		cfg, err := LoadAuthConfigForAddress(addr)
		if err != nil || cfg.AuthToken != want {
			t.Fatalf("wrong token selection for %s", addr)
		}
	}
	t.Setenv("GRPC_AUTH_TOKEN", "explicit")
	t.Setenv("DOCREADER_ADDR", "")
	for addr, want := range map[string]string{
		"docreader:50051":       "explicit",
		"localhost:50051":       "explicit",
		"127.0.0.1:50051":       "explicit",
		"another.example:50051": "",
		"docreader:50052":       "",
	} {
		cfg, err := LoadAuthConfigForAddress(addr)
		if err != nil || cfg.AuthToken != want {
			t.Fatalf(
				"unexpected GRPC_AUTH_TOKEN for %s: got %q want %q (err=%v)",
				addr, cfg.AuthToken, want, err,
			)
		}
	}

	t.Setenv("DOCREADER_ADDR", "docreader.internal:50051")
	for addr, want := range map[string]string{
		"docreader.internal:50051": "explicit",
		"docreader:50051":          "explicit",
		"localhost:50051":          "",
		"attacker.example:50051":   "",
	} {
		cfg, err := LoadAuthConfigForAddress(addr)
		if err != nil || cfg.AuthToken != want {
			t.Fatalf(
				"unexpected DOCREADER_ADDR token for %s: got %q want %q (err=%v)",
				addr, cfg.AuthToken, want, err,
			)
		}
	}
}
