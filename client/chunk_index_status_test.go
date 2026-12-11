package client

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestChunkReadsRetainEditingState(t *testing.T) {
	const chunk = `{"id":"chunk-1","content_revision":3,"index_status":"processing","last_editor_id":"editor-1"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/chunks/by-id/chunk-1":
			if _, err := fmt.Fprintf(w, `{"success":true,"data":%s}`, chunk); err != nil {
				t.Error(err)
			}
		case "/api/v1/chunks/doc-1":
			if _, err := fmt.Fprintf(w, `{"success":true,"data":[%s],"total":1}`, chunk); err != nil {
				t.Error(err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	listed, _, err := c.ListKnowledgeChunks(context.Background(), "doc-1", 1, 10)
	if err != nil || len(listed) != 1 {
		t.Fatalf("list returned %+v, %v", listed, err)
	}
	found, err := c.GetChunkByIDOnly(context.Background(), "chunk-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []*Chunk{&listed[0], found} {
		if item.IndexStatus != "processing" || item.LastEditorID != "editor-1" || item.ContentRevision != 3 {
			t.Errorf("returned chunk = %+v", item)
		}
	}
}
