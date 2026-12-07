package volcengineknowledge

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The provider has read the complete request before failing. A second send
// would repeat a physical model call whose first outcome may be unknown.
func TestRerankDoesNotReplayAcceptedRequests(t *testing.T) {
	for _, failure := range []string{"lost_reply", "truncated_reply", "server_error"} {
		t.Run(failure, func(t *testing.T) {
			var accepted atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if _, err := io.Copy(io.Discard, r.Body); err != nil {
					t.Error(err)
					return
				}
				if accepted.Add(1) > 1 {
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"code":0,"data":{"scores":[0.8]}}`))
					return
				}
				if failure == "server_error" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				conn, buffer, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = conn.Close() }()
				if failure == "truncated_reply" {
					_, err = buffer.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\n{")
					if err == nil {
						err = buffer.Flush()
					}
					if err != nil {
						t.Error(err)
					}
				}
			}))
			defer server.Close()
			client, err := New(Config{
				AccessKey: "synthetic-access", SecretKey: "synthetic-secret",
				BaseURL: server.URL, Model: "synthetic-rerank", Client: server.Client(),
			})
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			results, err := client.Rerank(ctx, "synthetic query", []string{"synthetic passage"})
			t.Logf("accepted physical requests: %d", accepted.Load())
			require.Error(t, err,
				"a lost or failed reply must remain an error, not turn into replay success")
			require.Nil(t, results)
			require.EqualValues(t, 1, accepted.Load(), "one admitted call must make one physical request")
		})
	}
}
