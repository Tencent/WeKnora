package core

import (
	"context"
	"net/http"
	"os"
	"testing"
	"time"
)

// Explicit opt-in, read-only provider acceptance. Success proves JSON tenant
// token recovery only; an empty Wiki list never proves selected-resource access.
func TestTenantTokenRecoveryLiveReadOnly(t *testing.T) {
	if os.Getenv("FEISHU_UPSTREAM_LIVE") != "1" {
		t.Skip("explicit live read-only acceptance is not enabled")
	}
	id, secret := os.Getenv("FEISHU_APP_ID"), os.Getenv("FEISHU_APP_SECRET")
	if id == "" || secret == "" {
		t.Fatal("live application credentials missing")
	}
	t.Setenv("FEISHU_API_RATE_LIMIT_RPS", "2")
	t.Setenv("FEISHU_API_RATE_LIMIT_BURST", "2")
	client := NewClient(&Config{AppID: id, AppSecret: secret})
	client.retry.maxRetries = 0
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if _, err := client.GetTenantAccessToken(ctx); err != nil {
		t.Fatalf("credential validation failed: %v", err)
	}
	const rejected = "knowhub-isolated-expired-token-probe"
	client.token.mu.Lock()
	client.token.cache = rejected
	client.token.expAt = time.Now().Add(time.Hour)
	client.token.mu.Unlock()
	var response struct {
		Data struct {
			Items []struct{} `json:"items"`
		} `json:"data"`
	}
	// Use the common JSON request path without the legacy ListWikiSpaces
	// informational logging of actual space titles and identifiers.
	err := client.doRequest(ctx, "live_token_recovery_probe", http.MethodGet, "/open-apis/wiki/v2/spaces?page_size=1", nil, &response)
	if err != nil {
		t.Fatalf("live JSON identity recovery failed: %v", err)
	}
	client.token.mu.Lock()
	recovered := client.token.cache != "" && client.token.cache != rejected
	client.token.mu.Unlock()
	if !recovered {
		t.Fatal("rejected cache was not recovered")
	}
	t.Logf("Live JSON token recovery passed; sampled Wiki spaces=%d; resource/content access NOT accepted", len(response.Data.Items))
}
