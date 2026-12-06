package vlm

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestBackgroundVLMPacesRequestsAcrossClients(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	t.Setenv("VLM_REQUESTS_PER_MINUTE", "1")
	limiter.SetGovernor(limiter.NewLocalLimiter(), 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 2 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"provider request quota exceeded"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"scanned page"},"finish_reason":"stop"}]}`))
	}))
	t.Cleanup(server.Close)

	row := &types.Model{
		ID:     "vision-model",
		Name:   "gpt-4o",
		Source: types.ModelSourceRemote,
		Parameters: types.ModelParameters{
			BaseURL: server.URL,
			APIKey:  "sk-test",
		},
	}
	newClient := func() VLM {
		t.Helper()
		client, err := NewVLM(ConfigFromModel(row, "", ""), nil)
		if err != nil {
			t.Fatal(err)
		}
		return client
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	images := [][]byte{picture.Bytes()}
	ctx := types.WithBackgroundTask(t.Context())
	if got, err := newClient().Predict(ctx, images, "caption"); err != nil || got != "scanned page" {
		t.Fatalf("first background request: got %q, err %v", got, err)
	}

	waiting, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, err := newClient().PredictWithOptions(waiting, images, "OCR", &PredictOptions{})
	if got := calls.Load(); got != 1 {
		t.Fatalf("second background VLM client reached the provider: got %d HTTP requests, want 1 (error: %v)", got, err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting for the request budget: got %v, want context deadline exceeded", err)
	}

	// Interactive calls are outside the background governor.
	_, _ = newClient().Predict(t.Context(), images, "interactive")
	if got := calls.Load(); got != 2 {
		t.Errorf("interactive request did not bypass pacing: got %d HTTP requests, want 2", got)
	}
}

func TestLegacyVLMUsesBackgroundRequestPacing(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	t.Setenv("VLM_REQUESTS_PER_MINUTE", "1")
	limiter.SetGovernor(limiter.NewLocalLimiter(), 0)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })

	var request map[string]interface{}
	server := newVLMChatTestServer(t, &request)
	t.Cleanup(server.Close)
	config := types.VLMConfig{BaseURL: server.URL, ModelName: "gpt-4o", APIKey: "sk-test"}
	ctx := types.WithBackgroundTask(t.Context())
	first, err := NewVLMFromLegacyConfig(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Predict(ctx, nil, "caption"); err != nil {
		t.Fatal(err)
	}
	if first.GetModelID() != "" {
		t.Fatal("legacy VLM unexpectedly exposes a registry model ID")
	}
	// The alternate spelling of the same endpoint must not get a fresh budget.
	config.BaseURL += "/"
	second, err := NewVLMFromLegacyConfig(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	waiting, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	if _, err := second.Predict(waiting, nil, "OCR"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second legacy client got %v, want context deadline exceeded", err)
	}
}
