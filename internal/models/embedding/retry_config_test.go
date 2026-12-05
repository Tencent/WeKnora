package embedding

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRemoteEmbeddingRetryBudget(t *testing.T) {
	allowLoopback(t)
	saved := retryPolicy
	retryPolicy = func() api.RetryPolicy { return api.RetryPolicy{MaxRetries: 3} }
	t.Cleanup(func() { retryPolicy = saved })

	for _, provider := range []struct{ provider, model string }{
		{"openai", "text-embedding-3-small"},
		{"aliyun", "tongyi-embedding-vision-plus"},
		{"volcengine", "doubao-embedding-vision-251215"},
		{"gemini", "gemini-embedding-001"},
		{"weknoracloud", "m"},
	} {
		t.Run(provider.provider, func(t *testing.T) {
			for _, tc := range []struct {
				value string
				calls int32
			}{
				{"0", 1},
				{"2", 3},
				{"", 4},
				{"-1", 4},
				{"invalid", 4},
				{"10", 11},
				{"11", 4},
				{" 1 ", 2},
				{"999999999999999999999999999", 4},
			} {
				t.Run("retries="+tc.value, func(t *testing.T) {
					t.Setenv("WEKNORA_EMBED_MAX_RETRIES", tc.value)
					var calls atomic.Int32
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						calls.Add(1)
						// Closing before a response produces a real transport failure.
						conn, _, err := w.(http.Hijacker).Hijack()
						if err != nil {
							t.Error(err)
							return
						}
						_ = conn.Close()
					}))
					t.Cleanup(server.Close)
					embedder, err := newEmbedder(Config{
						Source: types.ModelSourceRemote, Provider: provider.provider,
						BaseURL: server.URL, ModelName: provider.model, APIKey: "test",
						AppID: "test", AppSecret: "test",
					}, nil, nil)
					require.NoError(t, err)
					_, err = embedder.BatchEmbed(context.Background(), []string{"text"})
					require.Error(t, err)
					require.Equal(t, tc.calls, calls.Load())
				})
			}
		})
	}
}
