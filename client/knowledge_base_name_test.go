package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

// FilterKnowledge searches across knowledge bases and labels each row with its
// knowledge base. The SDK used to drop that field, so callers had to fetch
// every knowledge base just to show where a document lives.
func TestKnowledgeResponsesRetainKnowledgeBaseName(t *testing.T) {
	document := `{"id":"doc","knowledge_base_id":"kb-1","knowledge_base_name":"Engineering","title":"runbook"}`
	transport := tagTransport(func(_ *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader(`{"success":true,"data":[` + document + `]}`)),
		}, nil
	})
	c := NewClient("https://example.test", WithTransport(transport))

	rows, _, err := c.FilterKnowledge(context.Background(), "runbook", 0, 20, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %v", rows)
	}
	if rows[0].KnowledgeBaseName != "Engineering" {
		t.Fatalf("knowledge_base_name = %q", rows[0].KnowledgeBaseName)
	}

	body, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["knowledge_base_name"]) != `"Engineering"` {
		t.Fatalf("field lost on re-marshal: %s", body)
	}
}

func TestKnowledgeWithoutKnowledgeBaseNameOmitsIt(t *testing.T) {
	data, err := json.Marshal(Knowledge{ID: "doc"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "knowledge_base_name") {
		t.Fatalf("empty name should stay omitted: %s", data)
	}
}
