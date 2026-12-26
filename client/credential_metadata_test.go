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

func TestCredentialMetadataResponses(t *testing.T) {
	ctx := context.Background()
	for _, resource := range []string{"models", "mcp-services"} {
		for _, endpoint := range []string{"list", "detail"} {
			for _, fixture := range []string{
				`{"id":"item","credentials":{"api_key":{"configured":true},` +
					`"token":{"configured":false},"provider_secret":{"configured":true}}}`,
				`{"id":"item","is_builtin":true}`,
			} {
				t.Run(resource+"/"+endpoint+"/"+fixture, func(t *testing.T) {
					transport := tagTransport(func(req *http.Request) (*http.Response, error) {
						path, data := "/api/v1/"+resource+"/item", fixture
						if endpoint == "list" {
							path, data = "/api/v1/"+resource, "["+fixture+"]"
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
					var result interface{}
					var err error
					switch resource + "/" + endpoint {
					case "models/list":
						result, err = c.ListModels(ctx)
					case "models/detail":
						result, err = c.GetModel(ctx, "item")
					case "mcp-services/list":
						result, err = c.ListMCPServices(ctx)
					case "mcp-services/detail":
						result, err = c.GetMCPService(ctx, "item")
					}
					if err != nil {
						t.Fatal(err)
					}
					encoded, err := json.Marshal(result)
					if err != nil {
						t.Fatal(err)
					}
					if endpoint == "list" {
						var items []json.RawMessage
						if err := json.Unmarshal(encoded, &items); err != nil || len(items) != 1 {
							t.Fatalf("list response = %s, %v", encoded, err)
						}
						encoded = items[0]
					}
					var got, want map[string]interface{}
					if err := json.Unmarshal(encoded, &got); err != nil {
						t.Fatal(err)
					}
					if err := json.Unmarshal([]byte(fixture), &want); err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(got["credentials"], want["credentials"]) {
						t.Errorf("credentials = %v, want %v", got["credentials"], want["credentials"])
					}
				})
			}
		}
	}
}
