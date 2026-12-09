package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSearchRetainsSourceMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		payload := `{"success":true,"data":[{"id":"chunk-1",` +
			`"chunk_metadata":{"questions":["Why?"],"score":0.25},` +
			`"knowledge_description":"Guide","knowledge_custom_metadata":"region: East"}]}`
		if _, err := w.Write([]byte(payload)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	c := NewClient(server.URL)
	for _, search := range []struct {
		name string
		run  func() ([]*SearchResult, error)
	}{
		{"knowledge", func() ([]*SearchResult, error) {
			return c.SearchKnowledge(context.Background(), &SearchKnowledgeRequest{Query: "q", KnowledgeBaseID: "kb"})
		}},
		{"hybrid", func() ([]*SearchResult, error) {
			return c.HybridSearch(context.Background(), "kb", &SearchParams{QueryText: "q"})
		}},
	} {
		t.Run(search.name, func(t *testing.T) {
			results, err := search.run()
			if err != nil || len(results) != 1 {
				t.Fatalf("results = %+v, error = %v", results, err)
			}
			data, err := json.Marshal(results[0])
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Chunk struct {
					Questions []string `json:"questions"`
					Score     float64  `json:"score"`
				} `json:"chunk_metadata"`
				Description string `json:"knowledge_description"`
				Custom      string `json:"knowledge_custom_metadata"`
			}
			if err := json.Unmarshal(data, &got); err != nil {
				t.Fatal(err)
			}
			if len(got.Chunk.Questions) != 1 || got.Chunk.Questions[0] != "Why?" || got.Chunk.Score != 0.25 ||
				got.Description != "Guide" || got.Custom != "region: East" {
				t.Errorf("metadata lost: %s", data)
			}
		})
	}
}
