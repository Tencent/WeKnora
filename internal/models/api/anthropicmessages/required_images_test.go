package anthropicmessages

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
)

func imageMessage() []api.Message {
	return []api.Message{{
		Role: "user",
		MultiContent: []api.MessageContentPart{
			{Type: "text", Text: "transcribe the page"},
			{Type: "image_url", ImageURL: &api.ImageURL{URL: "data:image/png;base64,AAAA"}},
		},
	}}
}

func rejectingImageServer(calls *atomic.Int32) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"type":"invalid_request_error",` +
			`"message":"image input is not supported by this model"}}`))
	}))
}

func TestRequiredImagesRejectsFallbackWithoutRetry(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	server := rejectingImageServer(&calls)
	defer server.Close()
	c := newClient(t, server.URL, nil)

	_, err := c.Chat(context.Background(), imageMessage(), &api.Options{RequireImages: true})
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("Chat error = %v, want ErrImagesRequired", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("server calls = %d, want 1 (no text-only retry)", got)
	}
}

func TestRequiredImagesRejectsStreamFallbackWithoutRetry(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	server := rejectingImageServer(&calls)
	defer server.Close()
	c := newClient(t, server.URL, nil)

	_, err := c.ChatStream(context.Background(), imageMessage(), &api.Options{RequireImages: true})
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("ChatStream error = %v, want ErrImagesRequired", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("server calls = %d, want 1 (no text-only retry)", got)
	}
}

func TestOrdinaryChatStillRetriesWithoutImages(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	server := rejectingImageServer(&calls)
	defer server.Close()
	c := newClient(t, server.URL, nil)

	_, err := c.Chat(context.Background(), imageMessage(), nil)
	if err == nil {
		t.Fatal("Chat error = nil, want the second request's 400")
	}
	if errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("ordinary chat must keep its text-only fallback, got %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("server calls = %d, want 2 (ordinary chat still retries)", got)
	}
}

func TestRequiredImagesRefusesRequestWithoutImages(t *testing.T) {
	c := newClient(t, "https://api.example.com", nil)
	if _, err := c.BuildRequestBody(
		[]api.Message{{Role: "user", Content: "hi"}}, &api.Options{RequireImages: true}, false,
	); !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("BuildRequestBody error = %v, want ErrImagesRequired", err)
	}
}
