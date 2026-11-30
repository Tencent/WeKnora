package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestChunkFieldsDoNotOverwriteOmittedContentOrEnabledState(t *testing.T) {
	text := "Corrected paragraph"
	enabled, disabled := true, false
	revision := 0
	for _, tc := range []struct {
		name        string
		content     *string
		enabled     *bool
		wantText    string
		wantEnabled bool
	}{
		{"content only", &text, nil, text, true},
		{"disable only", nil, &disabled, "Original paragraph", false},
		{"enable only", nil, &enabled, "Original paragraph", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := tagTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodPut || r.URL.Path != "/api/v1/chunks/doc/chunk" {
					t.Errorf("request=%s %s", r.Method, r.URL.Path)
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				if string(body["expected_revision"]) != "0" {
					t.Errorf("revision=%s", body["expected_revision"])
				}
				if (tc.content != nil) != (body["content"] != nil) {
					t.Errorf("content presence=%s", body["content"])
				}
				if (tc.enabled != nil) != (body["is_enabled"] != nil) {
					t.Errorf("enabled presence=%s", body["is_enabled"])
				}
				// Decode the same pointer fields as the server's UpdateChunkRequest.
				var patch struct {
					Content *string `json:"content"`
					Enabled *bool   `json:"is_enabled"`
				}
				encoded, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				if err = json.Unmarshal(encoded, &patch); err != nil {
					t.Fatal(err)
				}
				result := Chunk{ID: "chunk", Content: "Original paragraph", IsEnabled: true}
				if patch.Content != nil {
					result.Content = *patch.Content
				}
				if patch.Enabled != nil {
					result.IsEnabled = *patch.Enabled
				}
				response, err := json.Marshal(ChunkResponse{Success: true, Data: result})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{
					StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(string(response))),
				}, nil
			})
			c := NewClient("https://example.test", WithTransport(transport))
			result, err := c.UpdateChunkFields(context.Background(), "doc", "chunk", &UpdateChunkFieldsRequest{
				Content: tc.content, IsEnabled: tc.enabled, ExpectedRevision: &revision,
			})
			if err != nil {
				t.Fatal(err)
			}
			if result.Content != tc.wantText || result.IsEnabled != tc.wantEnabled {
				t.Fatalf("result=%+v", result)
			}
		})
	}
}
