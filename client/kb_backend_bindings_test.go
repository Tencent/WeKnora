package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestKnowledgeBaseRetainsBackendBindings(t *testing.T) {
	for _, list := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			item := map[string]interface{}{"id": "kb", "storage_backend_id": "files-1", "vector_store_id": "vectors-2"}
			var data interface{} = item
			if list {
				data = []interface{}{item}
			}
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"success": true, "data": data})
		}))
		c := NewClient(srv.URL)
		var value interface{}
		if list {
			rows, err := c.ListKnowledgeBases(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 {
				t.Fatal(rows)
			}
			value = rows[0]
		} else {
			row, err := c.GetKnowledgeBase(context.Background(), "kb")
			if err != nil {
				t.Fatal(err)
			}
			value = row
		}
		srv.Close()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]interface{}
		if err = json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		for key, want := range map[string]string{"storage_backend_id": "files-1", "vector_store_id": "vectors-2"} {
			if fields[key] != want {
				t.Errorf("%s=%v; want %s", key, fields[key], want)
			}
		}
	}
}
