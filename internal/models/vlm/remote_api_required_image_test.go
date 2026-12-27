package vlm

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRemoteVLMRequiresImages(t *testing.T) {
	withVLMSSRFWhitelist(t, "127.0.0.1")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if strings.Contains(string(body), "image") {
			http.Error(w, "image input unsupported", http.StatusBadRequest)
			return
		}
		// A fallback here looks successful but would index a fabricated caption.
		_, _ = fmt.Fprint(w, `{"choices":[{"message":{"content":"fake caption"}}]}`)
	}))
	defer server.Close()
	cfg := Config{BaseURL: server.URL, Provider: "openai", ModelName: "vision", APIKey: "test"}
	t.Run("compat filters parts", func(t *testing.T) {
		cfg.Spec = &types.ModelSpecOverride{Compat: map[string]any{"supports_multi_content": false}}
		model, err := NewRemoteAPIVLM(&cfg)
		require.NoError(t, err)
		got, err := model.Predict(t.Context(), [][]byte{testPNG}, "描述")
		require.ErrorContains(t, err, "supports_multi_content")
		require.Empty(t, got)
		require.Zero(t, calls.Load())
	})
	for _, protocol := range []string{
		"openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai",
	} {
		t.Run(protocol, func(t *testing.T) {
			calls.Store(0)
			cfg.Spec = &types.ModelSpecOverride{API: protocol}
			model, err := NewRemoteAPIVLM(&cfg)
			require.NoError(t, err)
			got, err := model.Predict(t.Context(), [][]byte{testPNG}, "描述")
			var rejected *api.HTTPError
			require.ErrorAs(t, err, &rejected)
			require.Equal(t, http.StatusBadRequest, rejected.StatusCode)
			require.Empty(t, got)
			require.EqualValues(t, 1, calls.Load(), "no text-only retry")
		})
	}
	t.Run("ordinary chat retains fallback", func(t *testing.T) {
		calls.Store(0)
		cfg.Spec = nil
		model, err := NewRemoteAPIVLM(&cfg)
		require.NoError(t, err)
		msg := api.Message{Role: "user", Content: "描述", Images: []string{"https://example.org/a.png"}}
		got, err := model.chat.Chat(t.Context(), []api.Message{msg}, nil)
		require.NoError(t, err)
		require.Equal(t, "fake caption", got.Content)
		require.EqualValues(t, 2, calls.Load())
	})
}
