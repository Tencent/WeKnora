package wecomdrive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/stretchr/testify/require"
)

type clientTransport func(*http.Request) (*http.Response, error)

func (f clientTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func clientResponse(body any) *http.Response {
	data, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}
}

func clientGatewayResponse(result string) *http.Response {
	return clientResponse(map[string]string{"results_json": result})
}

func TestClientAuthenticationAndRefresh(t *testing.T) {
	for _, expiredAgain := range []bool{false, true} {
		t.Run(fmt.Sprintf("expired_again=%t", expiredAgain), func(t *testing.T) {
			c := newClient("robot", "private-secret")
			c.gate = &requestGate{}
			var auth, calls int
			c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "https", r.URL.Scheme)
				require.Equal(t, "qyapi.weixin.qq.com", r.URL.Host)
				require.Empty(t, r.URL.RawQuery)
				require.Equal(t, http.MethodPost, r.Method)
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.NotContains(t, string(body), "private-secret")
				if r.URL.Path == "/cgi-bin/aibot/cli/get_cli_config" {
					auth++
					require.LessOrEqual(t, auth, 2)
					require.Empty(t, r.Header.Get("Authorization"))
					var signed struct {
						BotID     string `json:"bot_id"`
						Time      int64  `json:"time"`
						Nonce     string `json:"nonce"`
						Signature string `json:"signature"`
						Source    int    `json:"bind_source"`
					}
					require.NoError(t, json.Unmarshal(body, &signed))
					require.Equal(t, "robot", signed.BotID)
					require.Equal(t, 1, signed.Source)
					require.Regexp(t, `^cli_[0-9]+_[0-9a-f]{8}$`, signed.Nonce)
					want := sha256.Sum256([]byte(fmt.Sprintf("private-secretrobot%d%s", signed.Time, signed.Nonce)))
					require.Equal(t, fmt.Sprintf("%x", want), signed.Signature)
					return clientResponse(map[string]any{"errcode": 0, "token": fmt.Sprint("token", auth)}), nil
				}
				calls++
				require.Equal(t, "/cli/disk/files/list", r.URL.Path)
				require.Equal(t, fmt.Sprint("Bearer token", calls), r.Header.Get("Authorization"))
				require.JSONEq(t, `{"payload":"{\"limit\":1}"}`, string(body))
				if calls == 1 {
					return clientResponse(map[string]any{"errcode": 853004}), nil
				}
				if expiredAgain {
					return clientGatewayResponse(`{"error":{"code":853004}}`), nil
				}
				return clientGatewayResponse(`{"result":"{\"count\":42}"}`), nil
			})
			require.NoError(t, c.authenticate(t.Context()))
			var out struct{ Count int }
			err := c.call(t.Context(), "/disk/files/list", map[string]int{"limit": 1}, &out)
			if expiredAgain {
				require.ErrorIs(t, err, tokenExpired)
			} else {
				require.NoError(t, err)
				require.Equal(t, 42, out.Count)
			}
			require.Equal(t, 2, auth)
			require.Equal(t, 2, calls)
		})
	}
}

func TestClientPoll(t *testing.T) {
	for _, mode := range []int{0, 1} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			c := newClient("robot", "secret")
			c.gate = &requestGate{}
			c.token = "issued"
			requests := 0
			c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				require.Equal(t, "Bearer issued", r.Header.Get("Authorization"))
				if requests == 1 {
					return clientGatewayResponse(fmt.Sprintf(`{"taskid":"job","poll_mode":%d}`, mode)), nil
				}
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				if mode == 0 {
					require.Equal(t, "/cli/task/query", r.URL.Path)
					require.Empty(t, r.Header.Get("X-Long-Poll-TaskId"))
					require.JSONEq(t, `{"method":"PollClawLongTask","payload":"{\"taskid\":\"job\"}"}`, string(body))
				} else {
					require.Equal(t, "/cli/disk/files/download", r.URL.Path)
					require.Equal(t, "job", r.Header.Get("X-Long-Poll-TaskId"))
					require.JSONEq(t, "{}", string(body))
				}
				switch requests {
				case 2:
					return nil, errors.New("connection interrupted")
				case 3:
					return clientGatewayResponse(
						`{"long_task_poll":{"done":false,"polling_interval_ms":800,"task_timeout":10}}`,
					), nil
				default:
					return clientGatewayResponse(
						`{"long_task_poll":{"done":true},"result":"{\"size\":123}"}`,
					), nil
				}
			})
			var out struct{ Size int }
			require.NoError(t, c.call(t.Context(), "/disk/files/download", struct{}{}, &out))
			require.Equal(t, 123, out.Size)
			require.Equal(t, 4, requests)
			require.Equal(t, 1800*time.Millisecond, time.Since(start))
		})
	}
}

func TestClientPollStops(t *testing.T) {
	for _, cancelEarly := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			start := time.Now()
			c := newClient("robot", "secret")
			c.gate = &requestGate{}
			c.token = "issued"
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/cli/task/query" {
					return clientGatewayResponse(`{"taskid":"job"}`), nil
				}
				if cancelEarly {
					time.AfterFunc(time.Millisecond, cancel)
				}
				return clientGatewayResponse(
					`{"long_task_poll":{"done":false,"polling_interval_ms":5000,"task_timeout":2}}`,
				), nil
			})
			err := c.call(ctx, "/doc/contents/get", struct{}{}, &struct{}{})
			if cancelEarly {
				require.ErrorIs(t, err, context.Canceled)
				require.Equal(t, time.Millisecond, time.Since(start))
			} else {
				require.ErrorIs(t, err, context.DeadlineExceeded)
				require.Equal(t, 2*time.Second, time.Since(start))
			}
		})
	}
}

func TestClientRejectsUnsafeAndMalformedResponses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply string
		want  string
	}{
		{"redirect", "", "302"},
		{"oversize", strings.Repeat("s", 257), "size limit"},
		{"outer", `{"errcode":850003,"errmsg":"private"}`, "850003"},
		{"inner", `{"results_json":"{\"error\":{\"code\":41,\"message\":\"private\"}}"}`, "41"},
		{"document", `{"results_json":"{\"result\":\"{\\\"errcode\\\":42}\"}"}`, "42"},
		{"file", `{"results_json":"{\"result\":\"{\\\"error\\\":{\\\"code\\\":43}}\"}"}`, "43"},
		{"missing result", `{"results_json":"{}"}`, "invalid WeCom result"},
		{"malformed", `{"results_json":"private"}`, "invalid WeCom results_json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClient("robot", "private")
			c.gate = &requestGate{}
			c.token = "private-token"
			c.maxResponseBytes = 256
			c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "qyapi.weixin.qq.com", r.URL.Host)
				if tc.name == "redirect" {
					return &http.Response{
						StatusCode: http.StatusFound,
						Header:     http.Header{"Location": {"https://other.example/private"}},
						Body:       http.NoBody,
					}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.reply))}, nil
			})
			err := c.call(t.Context(), "/disk/files/get", struct{}{}, &struct{}{})
			require.ErrorContains(t, err, tc.want)
			require.NotContains(t, err.Error(), "private")
		})
	}
}

func TestClientPollUsesServerTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newClient("robot", "secret")
		c.gate = &requestGate{}
		c.token = "issued"
		start := time.Now()
		c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/cli/task/query" {
				return clientGatewayResponse(`{"taskid":"job"}`), nil
			}
			if time.Since(start) < 130*time.Second {
				return clientGatewayResponse(
					`{"long_task_poll":{"done":false,"polling_interval_ms":10000,"task_timeout":180}}`,
				), nil
			}
			return clientGatewayResponse(`{"long_task_poll":{"done":true},"result":"{}"}`), nil
		})
		require.NoError(t, c.call(t.Context(), "/disk/files/download", struct{}{}, &struct{}{}))
		require.Equal(t, 130*time.Second, time.Since(start))
	})
}

func TestClientRetriesRateLimitsAtEachLayer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limited *http.Response
	}{
		{"http", &http.Response{StatusCode: 429, Body: http.NoBody}},
		{"envelope", clientResponse(map[string]int{"errcode": 850005})},
		{"gateway", clientGatewayResponse(`{"error":{"code":850005}}`)},
		{"service", clientGatewayResponse(`{"result":"{\"errcode\":850005}"}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newClient("robot", "secret")
				c.gate = &requestGate{interval: requestInterval}
				c.token = "issued"
				start := time.Now()
				calls := 0
				c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
					calls++
					require.Equal(t, "/cli/disk/files/list", r.URL.Path)
					body, err := io.ReadAll(r.Body)
					require.NoError(t, err)
					require.JSONEq(t, `{"payload":"{\"cursor\":\"page2\"}"}`, string(body))
					if calls == 1 {
						return tc.limited, nil
					}
					return clientGatewayResponse(`{"result":"{\"count\":42}"}`), nil
				})
				var out struct{ Count int }
				require.NoError(t, c.call(t.Context(), "/disk/files/list", map[string]string{"cursor": "page2"}, &out))
				require.Equal(t, 42, out.Count)
				require.Equal(t, 2, calls)
				require.Equal(t, 30*time.Second, time.Since(start))
			})
		})
	}
}

func TestClientRateLimitDuringAuthAndPoll(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newClient("robot", "secret")
		c.gate = &requestGate{interval: requestInterval}
		start := time.Now()
		var auth, submissions, polls int
		c.http.Transport = clientTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case authPath:
				auth++
				var body struct{ Time int64 }
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				require.Equal(t, time.Now().Unix(), body.Time)
				if auth == 1 {
					return clientResponse(map[string]int{"errcode": 850005}), nil
				}
				return clientResponse(map[string]string{"token": "issued"}), nil
			case "/cli/disk/files/download":
				submissions++
				return clientGatewayResponse(`{"taskid":"job"}`), nil
			default:
				require.Equal(t, "/cli/task/query", r.URL.Path)
				polls++
				if polls == 1 {
					return clientResponse(map[string]int{"errcode": 850005}), nil
				}
				return clientGatewayResponse(`{"long_task_poll":{"done":true},"result":"{}"}`), nil
			}
		})
		require.NoError(t, c.call(t.Context(), "/disk/files/download", struct{}{}, &struct{}{}))
		require.Equal(t, 2, auth)
		require.Equal(t, 1, submissions)
		require.Equal(t, 2, polls)
		require.Equal(t, 60*time.Second+requestInterval, time.Since(start))
	})
}

func TestClientRateLimitSharedByBotAndCancelable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gate := &requestGate{interval: requestInterval}
		c := newClient("bot", "secret")
		c.gate = gate
		c.token = "issued"
		start := time.Now()
		var attempts, notices int
		c.onRetry = func(attempt int, delay time.Duration) {
			notices++
			require.Equal(t, notices, attempt)
			require.Equal(t, 30*time.Second, delay)
		}
		c.http.Transport = clientTransport(func(*http.Request) (*http.Response, error) {
			attempts++
			return clientResponse(map[string]any{"errcode": 850005, "errmsg": "private"}), nil
		})
		err := c.call(t.Context(), "/disk/files/list", struct{}{}, &struct{}{})
		require.ErrorIs(t, err, datasource.ErrRateLimited)
		require.NotContains(t, err.Error(), "private")
		require.Equal(t, 3, attempts)
		require.Equal(t, 2, notices)
		require.Equal(t, 60*time.Second, time.Since(start))

		// A new picker or task for the same bot observes the last cooldown.
		other := newClient("other", "secret")
		other.gate = gate
		same := newClient("bot", "new-secret")
		same.gate = gate
		var sent int
		send := func() error { sent++; return nil }
		require.NoError(t, other.withRateLimit(t.Context(), false, send))
		require.Equal(t, 60*time.Second, time.Since(start))
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		require.ErrorIs(t, same.withRateLimit(ctx, false, send), context.DeadlineExceeded)
		require.Equal(t, 1, sent)
		require.NoError(t, same.withRateLimit(t.Context(), false, send))
		require.Equal(t, 90*time.Second, time.Since(start))
		require.NoError(t, c.withRateLimit(t.Context(), false, send))
		require.Equal(t, 90*time.Second+requestInterval, time.Since(start))
	})
}

func TestPollDeadlineDuringRateLimitPreservesBothErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newClient("robot", "secret")
		c.gate = &requestGate{interval: requestInterval}
		c.token = "issued"
		calls := 0
		c.http.Transport = clientTransport(func(*http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				return clientGatewayResponse(`{"taskid":"job"}`), nil
			case 2:
				return clientGatewayResponse(`{"long_task_poll":{"done":false,"task_timeout":60}}`), nil
			default:
				return clientResponse(map[string]int{"errcode": 850005}), nil
			}
		})
		err := c.call(t.Context(), "/disk/files/download", struct{}{}, &struct{}{})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.ErrorIs(t, err, datasource.ErrRateLimited)
		require.NoError(t, t.Context().Err())
		require.Equal(t, 4, calls)
	})
}
