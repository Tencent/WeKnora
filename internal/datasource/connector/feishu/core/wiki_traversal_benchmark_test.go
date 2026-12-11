package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// Synthetic baseline only: real shared limiter, eight independent directories,
// one page each, five milliseconds provider latency. Never a live Wiki claim.
func BenchmarkWikiDirectoryTraversalSerial(b *testing.B) {
	b.Setenv("FEISHU_API_RATE_LIMIT_RPS", "2")
	b.Setenv("FEISHU_API_RATE_LIMIT_BURST", "2")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(5 * time.Millisecond)
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = fmt.Fprint(w, `{"code":0,"tenant_access_token":"benchmark","expire":7200}`)
			return
		}
		response := WikiNodeListResponse{}
		if r.URL.Query().Get("parent_node_token") == "" {
			for i := 0; i < 8; i++ {
				response.Data.Items = append(response.Data.Items, WikiNode{
					NodeToken: fmt.Sprintf("dir%d", i), HasChild: true,
				})
			}
		}
		_ = json.NewEncoder(w).Encode(response)
	}))
	defer server.Close()
	client := NewClient(&Config{AppID: "benchmark", AppSecret: "synthetic", BaseURL: server.URL})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := client.ListWikiNodesRecursiveFrom(context.Background(), "space", ""); err != nil {
			b.Fatal(err)
		}
	}
}
