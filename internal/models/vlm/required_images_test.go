package vlm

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
	"github.com/Tencent/WeKnora/internal/types"
)

// TestRemoteAPIVLMRefusesTextOnlyFallbackForImageTask is the first half of
// #6993: an endpoint that rejects image input used to trigger the chat
// client's "retry without images" fallback, and the VLM accepted the
// text-only reply as a successful caption/OCR result. With images attached the
// call must fail instead, and the endpoint must not receive a stripped retry.
func TestRemoteAPIVLMRefusesTextOnlyFallbackForImageTask(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), `"image_url"`) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"image input is not supported by this model",` +
				`"type":"invalid_request_error"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-test","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"a plain gray background"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	v, err := NewRemoteAPIVLM(&Config{BaseURL: server.URL, ModelName: "qwen3-vl", APIKey: "sk-test"})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM: %v", err)
	}
	got, err := v.Predict(context.Background(), [][]byte{testPNG}, "describe the image")
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("Predict() = (%q, %v), want ErrImagesRequired", got, err)
	}
	if got != "" {
		t.Errorf("Predict() returned text-only content %q for a failed image task", got)
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("server calls = %d, want 1 (no text-only retry)", n)
	}
}

// TestRemoteAPIVLMRefusesCompatFlattenedImageTask is the second half of #6993:
// a model row pinned with supports_multi_content=false flattens image parts to
// plain text before sending. A VLM call that carries images must fail rather
// than send that text-only prompt and accept the reply as a caption.
func TestRemoteAPIVLMRefusesCompatFlattenedImageTask(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"chatcmpl-test","object":"chat.completion","choices":[{"index":0,` +
			`"message":{"role":"assistant","content":"a caption"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()

	v, err := NewRemoteAPIVLM(&Config{
		BaseURL:   server.URL,
		ModelName: "qwen3-vl",
		APIKey:    "sk-test",
		Provider:  "openai",
		Spec: &types.ModelSpecOverride{
			Compat: map[string]any{"supports_multi_content": false},
		},
	})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM: %v", err)
	}
	got, err := v.Predict(context.Background(), [][]byte{testPNG}, "describe the image")
	if !errors.Is(err, api.ErrImagesRequired) {
		t.Fatalf("Predict() = (%q, %v), want ErrImagesRequired", got, err)
	}
	if got != "" {
		t.Errorf("Predict() returned %q for a flattened image request", got)
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("server calls = %d, want 0 (flattened request must not be sent)", n)
	}
}

// TestRemoteAPIVLMAllowsTextOnlyProbeWithoutImages keeps the probe path
// (Predict with no images) working: there is no image to require, so the call
// still succeeds.
func TestRemoteAPIVLMAllowsTextOnlyProbeWithoutImages(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	var last map[string]interface{}
	server := newVLMChatTestServer(t, &last)
	defer server.Close()

	v, err := NewRemoteAPIVLM(&Config{BaseURL: server.URL, ModelName: "qwen3-vl", APIKey: "sk-test"})
	if err != nil {
		t.Fatalf("NewRemoteAPIVLM: %v", err)
	}
	got, err := v.Predict(context.Background(), nil, "ping")
	if err != nil {
		t.Fatalf("Predict() error = %v, want nil for a text-only probe", err)
	}
	if got != "extracted text" {
		t.Errorf("Predict() = %q, want extracted text", got)
	}
}
