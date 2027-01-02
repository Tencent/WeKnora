package openaicompletions

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestChatEmptyChoicesAndGatewayErrors(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")

	longCN := strings.Repeat("中文诊断信息", 60)
	t.Run("empty choices returns ErrEmptyResponse with UTF-8 safe snippet", func(t *testing.T) {
		body := "{\n  \"id\": \"chatcmpl-empty\",\n  \"choices\": [],\n  \"note\": \"" + longCN + "\"\n}"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		_, err := c.Chat(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.ErrorIs(t, err, api.ErrEmptyResponse)
		require.Contains(t, err.Error(), `"id":"chatcmpl-empty"`)
		require.Contains(t, err.Error(), "中文诊断信息")
		require.True(t, utf8.ValidString(err.Error()))
		require.Less(t, len([]rune(err.Error())), 340)
	})

	t.Run("success code with empty choices stays ErrEmptyResponse", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"msg":"ok","choices":[]}`))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		_, err := c.Chat(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.ErrorIs(t, err, api.ErrEmptyResponse)
		require.Contains(t, err.Error(), `"choices":[]`)
	})

	t.Run("non-standard 2xx gateway errors surface code and message", func(t *testing.T) {
		cases := []struct {
			name string
			body string
			want string
		}{
			{
				"top-level rate limit",
				`{"code":429,"msg":"调用频率（qpm）超限"}`,
				"API error (code 429): 调用频率（qpm）超限",
			},
			{
				"string error field",
				`{"error":"upstream overloaded"}`,
				"API error: upstream overloaded",
			},
			{
				"error object with msg and code",
				`{"error":{"msg":"服务繁忙","code":503}}`,
				"API error (code 503): 服务繁忙",
			},
			{
				"error object with code and message",
				`{"error":{"code":401,"message":"invalid api key"}}`,
				"API error (code 401): invalid api key",
			},
			{
				"error object without message falls back to type",
				`{"error":{"code":"rate_limit_exceeded","type":"rate_limit"}}`,
				"API error (code rate_limit_exceeded): rate_limit",
			},
			{
				"top-level non-zero code without message",
				`{"code":502,"choices":[]}`,
				"API error (code 502)",
			},
			{
				"FastAPI detail array",
				`{"detail":[{"loc":["body","messages"],"msg":"field required"}]}`,
				"API error: field required",
			},
			{
				"structured error detail alongside code and message",
				`{"error":{"code":429,"message":"rate limit","detail":{"qpm":60}}}`,
				"API error (code 429): rate limit",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()

				c := newClient(t, func(cfg *Config) {
					cfg.Endpoint.BaseURL = srv.URL
					cfg.Endpoint.Client = srv.Client()
				})
				_, err := c.Chat(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
				require.EqualError(t, err, tc.want)
				require.False(t, errors.Is(err, api.ErrEmptyResponse))
				var gwErr *api.GatewayError
				require.ErrorAs(t, err, &gwErr)
			})
		}
	})

	t.Run("benign error markers and structured metadata alongside choices succeed", func(t *testing.T) {
		for _, body := range []string{
			`{"error":false,"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"error":0,"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"error":{"code":0,"message":""},"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"code":0,"msg":"ok","choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`,
			`{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}],` +
				`"detail":{"trace":"1"},"message":{"nested":true}}`,
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(body))
			}))
			c := newClient(t, func(cfg *Config) {
				cfg.Endpoint.BaseURL = srv.URL
				cfg.Endpoint.Client = srv.Client()
			})
			resp, err := c.Chat(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
			srv.Close()
			require.NoError(t, err)
			require.Equal(t, "ok", resp.Content)
		}
	})
}

func TestChatStreamNonStandardErrors(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	for _, tc := range []struct {
		name       string
		payload    string
		want       string
		wantStatus int
	}{
		{"string error", "data: {\"error\":\"stream limit\"}\n\n", "API stream error: stream limit", 0},
		{
			"object msg+code",
			"data: {\"error\":{\"code\":429,\"msg\":\"服务繁忙\"}}\n\n",
			"API stream error (code 429): 服务繁忙",
			429,
		},
		{
			"top-level gateway 429",
			"data: {\"code\":429,\"msg\":\"调用频率（qpm）超限\"}\n\n",
			"API stream error (code 429): 调用频率（qpm）超限",
			429,
		},
		{
			"top-level gateway 401 before DONE",
			"data: {\"code\":401,\"msg\":\"invalid api key\"}\n\ndata: [DONE]\n\n",
			"API stream error (code 401): invalid api key",
			401,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte(tc.payload))
			}))
			defer srv.Close()

			c := newClient(t, func(cfg *Config) {
				cfg.Endpoint.BaseURL = srv.URL
				cfg.Endpoint.Client = srv.Client()
			})
			ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
			require.NoError(t, err)
			var last types.StreamResponse
			for ev := range ch {
				last = ev
			}
			require.Equal(t, types.ResponseTypeError, last.ResponseType)
			require.Equal(t, tc.want, last.Content)
			var gwErr *api.GatewayError
			require.ErrorAs(t, last.StreamCause, &gwErr)
			require.Equal(t, tc.wantStatus, gwErr.HTTPStatus)
		})
	}

	t.Run("benign usage chunk with code 0 does not fail stream", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(
				"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\n" +
					"data: {\"code\":0,\"msg\":\"ok\",\"choices\":[],\"usage\":{\"total_tokens\":5}}\n\n" +
					"data: [DONE]\n\n",
			))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)
		var content string
		var last types.StreamResponse
		for ev := range ch {
			require.NotEqual(t, types.ResponseTypeError, ev.ResponseType)
			content += ev.Content
			last = ev
		}
		require.Equal(t, "hi", content)
		require.True(t, last.Done)
	})

	t.Run("HTTP 200 application/json gateway error on stream endpoint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":401,"msg":"invalid api key"}`))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		_, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.Error(t, err)
		var gwErr *api.GatewayError
		require.ErrorAs(t, err, &gwErr)
		require.Equal(t, 401, gwErr.HTTPStatus)
		require.Contains(t, err.Error(), "API error (code 401): invalid api key")
	})

	t.Run("HTTP 200 application/json single completion fallback on stream endpoint", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"json-reply"},"finish_reason":"stop"}]}`))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)
		var content string
		var last types.StreamResponse
		for ev := range ch {
			content += ev.Content
			last = ev
		}
		require.Equal(t, "json-reply", content)
		require.True(t, last.Done)
		require.Equal(t, "stop", last.FinishReason)
	})

	t.Run("mislabeled application/json SSE streams frames live before EOF", func(t *testing.T) {
		release := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"live\"}}]}\n\n"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(
				"data: {\"choices\":[{\"delta\":{\"content\":\"-tail\"},\"finish_reason\":\"stop\"}]}\n\n" +
					"data: [DONE]\n\n",
			))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)

		first, ok := <-ch
		require.True(t, ok)
		require.Equal(t, "live", first.Content)
		close(release)

		var tail string
		for ev := range ch {
			tail += ev.Content
		}
		require.Equal(t, "-tail", tail)
	})

	t.Run("SSE with zero choices followed by DONE returns ErrEmptyResponse", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"id\":\"req-empty\",\"choices\":[]}\n\ndata: [DONE]\n\n"))
		}))
		defer srv.Close()

		c := newClient(t, func(cfg *Config) {
			cfg.Endpoint.BaseURL = srv.URL
			cfg.Endpoint.Client = srv.Client()
		})
		ch, err := c.ChatStream(context.Background(), []api.Message{{Role: "user", Content: "hi"}}, nil)
		require.NoError(t, err)
		var last types.StreamResponse
		for ev := range ch {
			last = ev
		}
		require.Equal(t, types.ResponseTypeError, last.ResponseType)
		require.ErrorIs(t, last.StreamCause, api.ErrEmptyResponse)
		require.Contains(t, last.Content, `"id":"req-empty"`)
	})
}
