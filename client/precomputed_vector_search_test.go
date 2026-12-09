package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestHybridSearchPrecomputedVector(t *testing.T) {
	for _, vector := range [][]float32{{0.1, 0.2}, nil} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/knowledge-bases/kb/hybrid-search" {
				t.Errorf("request = %s %s", r.Method, r.URL.Path)
			}
			var body struct {
				Query           string    `json:"query_text"`
				Embedding       []float32 `json:"query_embedding"`
				DisableKeywords bool      `json:"disable_keywords_match"`
				DisableVector   bool      `json:"disable_vector_match"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if !reflect.DeepEqual(body.Embedding, vector) {
				t.Errorf("embedding = %v, want %v", body.Embedding, vector)
			}
			if vector != nil && (body.Query != "" || !body.DisableKeywords || body.DisableVector) {
				t.Errorf("invalid vector-only request: %+v", body)
			}
			if _, err := w.Write([]byte(`{"success":true,"data":[{"id":"chunk-1"}]}`)); err != nil {
				t.Error(err)
			}
		}))
		params := &SearchParams{QueryEmbedding: vector, DisableKeywordsMatch: vector != nil}
		if vector == nil {
			params.QueryText = "text query"
		}
		results, err := NewClient(server.URL).HybridSearch(context.Background(), "kb", params)
		server.Close()
		if err != nil || len(results) != 1 || results[0].ID != "chunk-1" {
			t.Fatalf("results = %+v, error = %v", results, err)
		}
	}
}
