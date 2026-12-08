package weaviate

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	sdk "github.com/weaviate/weaviate-go-client/v5/weaviate"
)

func TestDeleteKnowledgeChecksCollectionBeforeDeleting(t *testing.T) {
	for _, state := range []string{"missing", "exists", "lookup-fails", "delete-fails"} {
		t.Run(state, func(t *testing.T) {
			deletes := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/v1/meta":
					_, _ = w.Write([]byte(`{"version":"1.37.3"}`))
				case strings.HasPrefix(r.URL.Path, "/v1/schema/"):
					switch state {
					case "missing":
						w.WriteHeader(http.StatusNotFound)
					case "lookup-fails":
						w.WriteHeader(http.StatusForbidden)
					default:
						_, _ = w.Write([]byte(`{"class":"Weknora_embeddings_3"}`))
					}
				case r.Method == http.MethodDelete && r.URL.Path == "/v1/batch/objects":
					deletes++
					if state != "exists" {
						w.WriteHeader(http.StatusInternalServerError)
					} else {
						_, _ = w.Write([]byte(`{"results":{"successful":0,"failed":0}}`))
					}
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			client, err := sdk.NewClient(sdk.Config{Scheme: "http", Host: strings.TrimPrefix(server.URL, "http://")})
			require.NoError(t, err)
			repo := &weaviateRepository{client: client, collectionBaseName: "Weknora_embeddings"}
			err = repo.DeleteByKnowledgeIDList(t.Context(), []string{"doc"}, 3, "file")
			if state == "lookup-fails" || state == "delete-fails" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if state == "missing" || state == "lookup-fails" {
				require.Zero(t, deletes)
			} else {
				require.Equal(t, 1, deletes)
			}
		})
	}
}
