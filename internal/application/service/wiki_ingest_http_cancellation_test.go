package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Exercise the production HTTP client through Wiki's request coalescing layer.
// A model that never sends headers or stops in the middle of a response must
// not prevent cancellation or a subsequent independent request from completing.
func TestWikiHTTPModelCancellationAndRecovery(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")
	for _, partialBody := range []bool{false, true} {
		name := "before_headers"
		if partialBody {
			name = "during_body"
		}
		t.Run(name, func(t *testing.T) {
			started, stopped := make(chan struct{}), make(chan struct{})
			shutdown := make(chan struct{})
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if calls.Add(1) == 1 {
					if partialBody {
						w.Header().Set("Content-Type", "application/json")
						_, _ = io.WriteString(w, `{"choices":[`)
						w.(http.Flusher).Flush()
					}
					close(started)
					select {
					case <-r.Context().Done():
					case <-shutdown:
					}
					close(stopped)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"recovered"},"finish_reason":"stop"}]}`)
			}))
			t.Cleanup(func() {
				close(shutdown)
				server.Close()
			})
			model := openaicompletions.New(openaicompletions.Config{
				Endpoint: api.Endpoint{
					BaseURL: server.URL, Model: "fixture", ModelID: "fixture", Client: server.Client(),
				},
				Settings: api.DefaultOpenAICompletions(),
			})
			svc := &wikiIngestService{}
			parent := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
			ctx, cancel := context.WithCancel(parent)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				_, err := svc.generateWithTemplate(ctx, model, "stalled request", nil)
				result <- err
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("model request did not reach the HTTP server")
			}
			cancel()
			select {
			case err := <-result:
				require.ErrorIs(t, err, context.Canceled)
			case <-time.After(3 * time.Second):
				t.Fatal("Wiki model call did not exit on cancellation")
			}
			select {
			case <-stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("the underlying HTTP request remained active after cancellation")
			}
			recoveryCtx, recoveryCancel := context.WithTimeout(parent, 3*time.Second)
			defer recoveryCancel()
			content, err := svc.generateWithTemplate(recoveryCtx, model, "independent recovery request", nil)
			require.NoError(t, err)
			require.Equal(t, "recovered", content)
			require.EqualValues(t, 2, calls.Load())
		})
	}
}

func TestWikiRetriesIncompleteHTTPResponse(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"choices":[`)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"recovered"},"finish_reason":"stop"}]}`)
	}))
	t.Cleanup(server.Close)
	model := openaicompletions.New(openaicompletions.Config{
		Endpoint: api.Endpoint{
			BaseURL: server.URL, Model: "fixture", ModelID: "fixture", Client: server.Client(),
		},
		Settings: api.DefaultOpenAICompletions(),
	})
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	content, err := (&wikiIngestService{}).generateWithTemplate(ctx, model, "test incomplete response", nil)
	require.NoError(t, err)
	require.Equal(t, "recovered", content)
	require.EqualValues(t, 2, calls.Load())
}

func TestWikiHTTPResponsesEmptyChoicesAndGatewayErrors(t *testing.T) {
	withSSRFWhitelist(t, "127.0.0.1")

	newHTTPModel := func(t *testing.T, handler http.HandlerFunc) *openaicompletions.Client {
		t.Helper()
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		return openaicompletions.New(openaicompletions.Config{
			Endpoint: api.Endpoint{
				BaseURL: server.URL, Model: "fixture", ModelID: "fixture", Client: server.Client(),
			},
			Settings: api.DefaultOpenAICompletions(),
		})
	}

	t.Run("retries empty choices and completes full ProcessWikiIngest", func(t *testing.T) {
		var alphaCalls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			prompt := ""
			for _, m := range req.Messages {
				prompt += "\n" + m.Content
			}
			w.Header().Set("Content-Type", "application/json")
			var reply string
			switch {
			case strings.Contains(prompt, "<slug>entity/alpha</slug>") && alphaCalls.Add(1) == 1:
				// Include a benign 401 substring in diagnostic metadata to ensure
				// ErrEmptyResponse never trips batch-wide authorization failure.
				_, _ = io.WriteString(w, `{"id":"req-empty","choices":[],"trace":"status 401"}`)
				return
			case strings.Contains(prompt, "<slug>entity/alpha</slug>"):
				reply = "SUMMARY: Alpha summary\n# Alpha\nRecovered after empty choices."
			case strings.Contains(prompt, "<slug>entity/beta</slug>"):
				reply = "SUMMARY: Beta summary\n# Beta\nBeta content."
			case strings.Contains(prompt, "chunk") && strings.Contains(prompt, "c000"):
				reply = `{"citations":{},"new_slugs":[]}`
			case strings.Contains(prompt, "candidate") || strings.Contains(prompt, "entities"):
				reply = `{"entities":[{"slug":"entity/alpha","name":"Alpha","description":"A"},` +
					`{"slug":"entity/beta","name":"Beta","description":"B"}],"concepts":[]}`
			default:
				reply = "SUMMARY: Doc summary\n# Doc\nSummary body."
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message":       map[string]any{"content": reply},
					"finish_reason": "stop",
				}},
			})
		})

		s, db, _, _, _ := newMeteredWikiBatch(t, nil)
		s.modelService = wikiPageRetryModelService{model: model}
		task := seedWikiLookupTask(t, s, db, "kb-1", "k-1")
		require.NoError(t, s.ProcessWikiIngest(context.Background(), task))

		var result types.WikiIngestResult
		require.NoError(t, db.First(&result).Error)
		require.Equal(t, "completed", result.Status)
		require.Nil(t, result.DeadLetterID)
		require.Equal(t, result.PagesTotal, result.PagesDone)
		require.EqualValues(t, 2, alphaCalls.Load())
	})

	t.Run("retries HTTP 200 gateway throttling", func(t *testing.T) {
		var calls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if calls.Add(1) == 1 {
				_, _ = io.WriteString(w, `{"code":429,"msg":"调用频率（qpm）超限"}`)
				return
			}
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"recovered"},"finish_reason":"stop"}]}`)
		})
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
		content, err := (&wikiIngestService{}).generateWithTemplate(ctx, model, "throttled 200", nil)
		require.NoError(t, err)
		require.Equal(t, "recovered", content)
		require.EqualValues(t, 2, calls.Load())
	})

	t.Run("fails fast on HTTP 200 gateway auth error", func(t *testing.T) {
		var calls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"code":401,"msg":"invalid api key"}`)
		})
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
		_, err := (&wikiIngestService{}).generateWithTemplate(ctx, model, "auth 200", nil)
		require.Error(t, err)
		require.ErrorIs(t, err, errWikiAuthorization)
		require.EqualValues(t, 1, calls.Load())
		require.Equal(t, "Model authorization failed. Check credentials and permissions", wikiStopReason(err))
	})

	t.Run("persistent empty choices keeps snippet in error and static message for UI", func(t *testing.T) {
		var calls atomic.Int32
		model := newHTTPModel(t, func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			// Timestamp embeds "429" to ensure ErrEmptyResponse snippets never
			// misclassify the static UI stop reason as rate limiting.
			_, _ = io.WriteString(w, `{"id":"secret-upstream-id","created":1742900000,"choices":[]}`)
		})
		ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
		_, err := (&wikiIngestService{}).generateWithTemplate(ctx, model, "persistent empty", nil)
		require.Error(t, err)
		require.ErrorIs(t, err, errWikiModelStopped)
		require.ErrorIs(t, err, api.ErrEmptyResponse)
		require.Contains(t, err.Error(), `"id":"secret-upstream-id"`)
		require.EqualValues(t, wikiLLMMaxAttempts, calls.Load())
		require.False(t, wikiRateLimitError(err))
		reason := wikiStopReason(err)
		require.Equal(t, "Model request failed. Check provider availability and configuration", reason)
		require.NotContains(t, reason, "secret-upstream-id")
	})
}
