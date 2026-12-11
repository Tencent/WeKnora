package embedding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/utils/ollama"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestOllamaEmbeddingTruncation pins how truncate_prompt_tokens reaches Ollama:
// an explicit value caps num_ctx, while 0 leaves the model's own context in
// charge (no silent 511-token cap) and still asks Ollama to truncate instead of
// failing on overlong input.
func TestOllamaEmbeddingTruncation(t *testing.T) {
	for _, tt := range []struct {
		name       string
		truncate   int
		wantNumCtx any // nil means num_ctx must be absent
	}{
		{"zero_uses_model_context", 0, nil},
		{"explicit_cap", 2048, float64(2048)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			requests := make(chan map[string]any, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/":
					w.WriteHeader(http.StatusOK)
				case "/api/tags":
					_, _ = w.Write([]byte(`{"models":[{"name":"bge-m3:latest"}]}`))
				case "/api/embed":
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						http.Error(w, err.Error(), http.StatusBadRequest)
						return
					}
					requests <- body
					_, _ = w.Write([]byte(`{"model":"bge-m3:latest","embeddings":[[0.1,0.2]]}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			t.Setenv("OLLAMA_BASE_URL", server.URL)
			svc, err := ollama.GetOllamaService()
			require.NoError(t, err)
			e, err := NewEmbedder(Config{
				Source: types.ModelSourceLocal, ModelName: "bge-m3:latest",
				Dimensions: 2, TruncatePromptTokens: tt.truncate,
			}, nil, svc)
			require.NoError(t, err)
			_, err = e.BatchEmbed(context.Background(), []string{"synthetic text"})
			require.NoError(t, err)
			body := <-requests
			assert.Equal(t, true, body["truncate"])
			opts, _ := body["options"].(map[string]any)
			if tt.wantNumCtx == nil {
				assert.NotContains(t, opts, "num_ctx")
			} else {
				assert.Equal(t, tt.wantNumCtx, opts["num_ctx"])
			}
		})
	}
}
