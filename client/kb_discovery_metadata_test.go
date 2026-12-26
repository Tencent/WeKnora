package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestKnowledgeBaseDiscoveryMetadata(t *testing.T) {
	fixtures := map[string]string{
		"shared": `{"id":"kb","my_permission":"viewer","vector_store_source":"shared"}`,
		"owned": `{"id":"kb","vector_store_name":"Production","vector_store_source":"user",` +
			`"vector_store_engine_type":"qdrant","vector_store_status":"unavailable"}`,
		"legacy": `{"id":"kb"}`,
	}
	for name, fixture := range fixtures {
		for _, endpoint := range []string{"detail", "list"} {
			t.Run(name+"/"+endpoint, func(t *testing.T) {
				transport := tagTransport(func(req *http.Request) (*http.Response, error) {
					data, path := fixture, "/api/v1/knowledge-bases/kb"
					if endpoint == "list" {
						data, path = "["+fixture+"]", "/api/v1/knowledge-bases"
					}
					if req.Method != http.MethodGet || req.URL.Path != path {
						t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(`{"success":true,"data":` + data + `}`)),
					}, nil
				})
				c := NewClient("https://example.test", WithTransport(transport))
				var kb *KnowledgeBase
				if endpoint == "list" {
					items, err := c.ListKnowledgeBases(context.Background())
					if err != nil || len(items) != 1 {
						t.Fatalf("ListKnowledgeBases() = %v, %v", items, err)
					}
					kb = &items[0]
				} else {
					var err error
					kb, err = c.GetKnowledgeBase(context.Background(), "kb")
					if err != nil {
						t.Fatal(err)
					}
				}
				encoded, err := json.Marshal(kb)
				if err != nil {
					t.Fatal(err)
				}
				var got, want map[string]interface{}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(fixture), &want); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{
					"my_permission", "vector_store_name", "vector_store_source",
					"vector_store_engine_type", "vector_store_status",
				} {
					if !reflect.DeepEqual(got[key], want[key]) {
						t.Errorf("%s = %v, want %v", key, got[key], want[key])
					}
				}
			})
		}
	}
}
