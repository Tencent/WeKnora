package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/sirupsen/logrus"
)

func TestGetTenantAccessTokenDoesNotLogCredentials(t *testing.T) {
	const appSecret = "app-secret-must-not-appear"
	for _, tenantToken := range []string{"tenant-token-must-not-appear", "xyz"} {
		t.Run(tenantToken, func(t *testing.T) {
			receivedSecret := make(chan string, 2)
			var calls atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" {
					t.Error("unexpected token request route")
				}
				var payload map[string]string
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				receivedSecret <- payload["app_secret"]
				_ = json.NewEncoder(w).Encode(TokenResponse{
					ApiResponse: ApiResponse{Code: 0}, TenantAccessToken: tenantToken, Expire: 7200,
				})
			}))
			defer server.Close()
			var logs bytes.Buffer
			recorder := logrus.New()
			recorder.SetOutput(&logs)
			recorder.SetLevel(logrus.DebugLevel)
			ctx := context.WithValue(context.Background(), types.LoggerContextKey, logrus.NewEntry(recorder))
			client := &Client{baseURL: server.URL, appID: "app-id", appSecret: appSecret, httpClient: server.Client()}
			for i := 0; i < 2; i++ {
				got, err := client.GetTenantAccessToken(ctx)
				if err != nil || got != tenantToken {
					t.Fatalf("token retrieval or cache failed: %v", err)
				}
			}
			if calls.Load() != 1 {
				t.Fatalf("cached token should avoid a second request; got %d", calls.Load())
			}
			if got := <-receivedSecret; got != appSecret {
				t.Fatalf("auth request app_secret = %q", got)
			}
			prefix, suffix := tenantToken[:min(8, len(tenantToken))], tenantToken[max(0, len(tenantToken)-4):]
			for _, fragment := range []string{
				appSecret, tenantToken, prefix, suffix,
				"app_secret", "tenant_access_token", "Authorization", "Bearer ",
			} {
				if strings.Contains(logs.String(), fragment) {
					t.Errorf("credential material or fragment was logged")
				}
			}
			if !strings.Contains(logs.String(), "expire=7200s") {
				t.Error("safe expiry diagnostics must remain")
			}
		})
	}
}
