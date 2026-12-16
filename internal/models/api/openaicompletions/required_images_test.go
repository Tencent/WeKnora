package openaicompletions

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func rejectingImageServer(t *testing.T, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"image input is not supported by this model"}}`))
	}))
}

func TestRequiredImagesRejectsFallbackWithoutRetry(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	server := rejectingImageServer(t, &calls)
	defer server.Close()
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL + "/v1", Model: "text-only", Auth: api.BearerAuth("sk")},
		Settings: api.DefaultOpenAICompletions(),
	})

	_, err := c.Chat(context.Background(), imageMessage(), &api.Options{RequireImages: true})
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("Chat error = %v, want ErrImagesRequired", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("server calls = %d, want 1 (no text-only retry)", got)
	}
	if !strings.Contains(err.Error(), "text-only") || !strings.Contains(err.Error(), "image input is not supported") {
		t.Errorf("error %q should name the model and keep the vendor rejection", err)
	}
}

func TestRequiredImagesRejectsStreamFallbackWithoutRetry(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	server := rejectingImageServer(t, &calls)
	defer server.Close()
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL + "/v1", Model: "text-only", Auth: api.BearerAuth("sk")},
		Settings: api.DefaultOpenAICompletions(),
	})

	_, err := c.ChatStream(context.Background(), imageMessage(), &api.Options{RequireImages: true})
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("ChatStream error = %v, want ErrImagesRequired", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("server calls = %d, want 1 (no text-only retry)", got)
	}
}

func TestRequiredImagesRefusesCompatFlattening(t *testing.T) {
	settings := api.DefaultOpenAICompletions()
	settings.SupportsMultiContent = false
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.example.com/v1", Model: "flattening-model"},
		Settings: settings,
	})

	body, err := c.BuildRequestBody(imageMessage(), &api.Options{RequireImages: true}, false)
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("BuildRequestBody error = %v, want ErrImagesRequired", err)
	}
	if body != nil {
		t.Fatalf("BuildRequestBody returned a body for a flattened required-image request: %v", body)
	}
	if !strings.Contains(err.Error(), "supports_multi_content") {
		t.Errorf("error %q should name the flattening config", err)
	}
}

func TestRequiredImagesRefusesRequestWithoutImages(t *testing.T) {
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.example.com/v1", Model: "any"},
		Settings: api.DefaultOpenAICompletions(),
	})
	if _, err := c.BuildRequestBody(
		[]api.Message{{Role: "user", Content: "hi"}}, &api.Options{RequireImages: true}, false,
	); !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("BuildRequestBody error = %v, want ErrImagesRequired", err)
	}
}

func TestOrdinaryChatStillRetriesWithoutImages(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	var calls atomic.Int32
	var retryBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if n == 1 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"image input is not supported by this model"}}`))
			return
		}
		retryBody = string(raw)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-test","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"text-only answer"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: server.URL + "/v1", Model: "text-only", Auth: api.BearerAuth("sk")},
		Settings: api.DefaultOpenAICompletions(),
	})

	resp, err := c.Chat(context.Background(), imageMessage(), nil)
	if err != nil {
		t.Fatalf("Chat error = %v, want the ordinary text-only fallback to succeed", err)
	}
	if resp.Content != "text-only answer" {
		t.Errorf("answer = %q, want text-only answer", resp.Content)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("server calls = %d, want 2 (ordinary chat still retries)", got)
	}
	if strings.Contains(retryBody, "image_url") {
		t.Errorf("fallback retry still carried image parts: %s", retryBody)
	}
}
