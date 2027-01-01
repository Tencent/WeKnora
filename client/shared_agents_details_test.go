package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListSharedAgentsRetainsIdentityAndAvailability(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/shared-agents" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		payload := `{"success":true,"data":[{"agent":{"id":"agent-1","name":"Support",` +
			`"tenant_id":8,"config":{"agent_mode":"smart-reasoning"}},"share_id":"share-1",` +
			`"permission":"viewer","source_tenant_id":8,"shared_at":"2026-01-01T00:00:00Z",` +
			`"shared_by_user_id":"user-1","shared_by_username":"Alice",` +
			`"web_search_ready":false,"disabled_by_me":true}]}`
		if _, err := w.Write([]byte(payload)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	agents, err := NewClient(server.URL).ListSharedAgents(context.Background())
	if err != nil || len(agents) != 1 {
		t.Fatalf("agents = %+v, error = %v", agents, err)
	}
	data, err := json.Marshal(agents[0])
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Agent struct {
			ID     string `json:"id"`
			Config struct {
				Mode string `json:"agent_mode"`
			} `json:"config"`
		} `json:"agent"`
		UserID   string `json:"shared_by_user_id"`
		Username string `json:"shared_by_username"`
		Ready    *bool  `json:"web_search_ready"`
		Disabled bool   `json:"disabled_by_me"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Agent.ID != "agent-1" || got.Agent.Config.Mode != "smart-reasoning" || got.UserID != "user-1" ||
		got.Username != "Alice" || got.Ready == nil || *got.Ready || !got.Disabled {
		t.Errorf("shared agent details lost: %s", data)
	}
}
