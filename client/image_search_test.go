package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestImageOnlyKnowledgeSearch(t *testing.T) {
	const image = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC"
	for _, queryImage := range []string{image, ""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body map[string]json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if queryImage != "" && string(body["query_image"]) != `"`+image+`"` {
				t.Errorf("query_image = %s, want the supplied PNG", body["query_image"])
			}
			if queryImage == "" && body["query_image"] != nil {
				t.Errorf("text search sent query_image: %s", body["query_image"])
			}
			response := `{"success":true,"data":[{"id":"parent","matched_images":[` +
				`{"chunk_id":"figure","knowledge_base_id":"kb","url":"images/figure.png"}]}]}`
			if _, err := fmt.Fprint(w, response); err != nil {
				t.Error(err)
			}
		}))
		request := SearchKnowledgeRequest{KnowledgeBaseID: "kb", Query: "diagram"}
		if queryImage != "" {
			request.Query = ""
			request.QueryImage = queryImage
		}
		hits, err := NewClient(srv.URL).SearchKnowledge(context.Background(), &request)
		srv.Close()
		if err != nil || len(hits) != 1 || len(hits[0].MatchedImages) != 1 {
			t.Fatalf("image search returned %+v, %v", hits, err)
		}
		matched := hits[0].MatchedImages[0]
		if matched.ChunkID != "figure" || matched.KnowledgeBaseID != "kb" || matched.URL != "images/figure.png" {
			t.Errorf("matched image = %+v", matched)
		}
	}
}
