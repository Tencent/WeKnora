package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestKnowledgeBaseGraphAttributesRoundTrip(t *testing.T) {
	response := `{"success":true,"data":{"id":"kb_1","extract_config":{"enabled":true,` +
		`"nodes":[{"name":"Device","attributes":["serial","revision"]}]}}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var payload struct {
				Extract struct {
					Nodes []struct{ Attributes []string } `json:"nodes"`
				} `json:"extract_config"`
			}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode create request: %v", err)
			} else if len(payload.Extract.Nodes) != 1 {
				t.Errorf("create request has %d nodes, want 1", len(payload.Extract.Nodes))
			} else if got := payload.Extract.Nodes[0].Attributes; !slices.Equal(got, []string{"serial", "revision"}) {
				t.Errorf("create request dropped node attributes: %v", got)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()

	ctx := context.Background()
	cli := NewClient(server.URL)
	kb, err := cli.GetKnowledgeBase(ctx, "kb_1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.CreateKnowledgeBase(ctx, kb); err != nil {
		t.Fatal(err)
	}
}
