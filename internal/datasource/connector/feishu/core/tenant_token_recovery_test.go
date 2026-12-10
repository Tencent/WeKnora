package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTenantTokenRecoveryJSONAndDownload(t *testing.T) {
	for _, binary := range []bool{false, true} {
		for _, status := range []int{http.StatusOK, http.StatusUnauthorized, http.StatusForbidden} {
			t.Run(fmt.Sprintf("binary=%v/status=%d", binary, status), func(t *testing.T) {
				fetches, calls := 0, 0
				ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
						fetches++
						fmt.Fprintf(w, `{"code":0,"tenant_access_token":"token-%d","expire":7200}`, fetches)
						return
					}
					calls++
					if calls == 1 {
						w.WriteHeader(status)
						fmt.Fprint(w, `{"code":99991663,"msg":"invalid token"}`)
						return
					}
					require.Equal(t, "Bearer token-2", r.Header.Get("Authorization"))
					fmt.Fprint(w, `{"code":0}`)
				}))
				defer ts.Close()
				c := fastRetryClient(&Config{AppID: "app", AppSecret: "secret", BaseURL: ts.URL}, 0)
				_, err := c.doRequestBytes(context.Background(), "download_file", http.MethodGet, "/target", nil, true, binary, 1024)
				if status == http.StatusForbidden {
					require.Error(t, err)
					require.Equal(t, 1, fetches)
					require.Equal(t, 1, calls)
				} else {
					require.NoError(t, err)
					require.Equal(t, 2, fetches)
					require.Equal(t, 2, calls)
				}
			})
		}
	}
}

func TestTenantTokenRecoveryPreservesNewerSharedToken(t *testing.T) {
	c := &Client{token: &tokenState{cache: "new", expAt: time.Now().Add(time.Hour)}}
	c.invalidateRejectedTenantToken("old")
	require.Equal(t, "new", c.token.cache)
	c.invalidateRejectedTenantToken("new")
	require.Empty(t, c.token.cache)
	require.True(t, c.token.expAt.IsZero())
}
