package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestModelResponseMetadata(t *testing.T) {
	for _, status := range []string{"active", "downloading", "download_failed"} {
		for _, list := range []bool{false, true} {
			t.Run(status+"/list="+strconv.FormatBool(list), func(t *testing.T) {
				modelJSON := `{"id":"model-1","name":"example","status":"` + status +
					`","is_builtin":true,"default_for":["KnowledgeQA","Utility"]}`
				transport := tagTransport(func(req *http.Request) (*http.Response, error) {
					wantPath := "/api/v1/models/model-1"
					data := modelJSON
					if list {
						wantPath = "/api/v1/models"
						data = "[" + data + "]"
					}
					if req.Method != http.MethodGet || req.URL.Path != wantPath {
						t.Fatalf("unexpected request: %s %s", req.Method, req.URL.Path)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     make(http.Header),
						Body:       io.NopCloser(strings.NewReader(`{"success":true,"data":` + data + `}`)),
					}, nil
				})
				c := NewClient("https://example.test", WithTransport(transport))
				var model *Model
				if list {
					models, err := c.ListModels(context.Background())
					if err != nil || len(models) != 1 {
						t.Fatalf("ListModels() = %v, %v", models, err)
					}
					model = &models[0]
				} else {
					var err error
					model, err = c.GetModel(context.Background(), "model-1")
					if err != nil {
						t.Fatal(err)
					}
				}
				// CLI JSON output marshals SDK models again; metadata must survive both steps.
				encoded, err := json.Marshal(model)
				if err != nil {
					t.Fatal(err)
				}
				var got, want map[string]interface{}
				if err := json.Unmarshal(encoded, &got); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(modelJSON), &want); err != nil {
					t.Fatal(err)
				}
				for key, value := range want {
					if !reflect.DeepEqual(got[key], value) {
						t.Errorf("%s = %v, want %v", key, got[key], value)
					}
				}
			})
		}
	}
}
