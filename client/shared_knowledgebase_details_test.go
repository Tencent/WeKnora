package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestListSharedKnowledgeBasesRetainsIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/shared-knowledge-bases" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		payload := `{"success":true,"data":[{"knowledge_base":{"id":"kb-1",` +
			`"name":"Guide","description":"Shared guide","tenant_id":8},` +
			`"share_id":"share-1","permission":"viewer","source_tenant_id":8,` +
			`"shared_at":"2026-01-01T00:00:00Z"}]}`
		if _, err := w.Write([]byte(payload)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	items, err := NewClient(server.URL).ListSharedKnowledgeBases(context.Background())
	if err != nil || len(items) != 1 {
		t.Fatalf("shared bases = %+v, error = %v", items, err)
	}
	data, err := json.Marshal(items[0])
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		KnowledgeBase struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			TenantID uint64 `json:"tenant_id"`
		} `json:"knowledge_base"`
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.KnowledgeBase.ID != "kb-1" || got.KnowledgeBase.Name != "Guide" || got.KnowledgeBase.TenantID != 8 {
		t.Errorf("shared knowledge base details lost: %s", data)
	}
}
