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

func TestKnowledgeResponsesRetainDocumentClassification(t *testing.T) {
	const document = `{
        "id":"doc","tag_id":"legacy",
        "tags":[{"id":"tag-1","seq_id":7,"name":"Operations","color":"#0052d9"},
                {"id":"tag-2","name":"Reviewed"}],
        "custom_metadata":{"department":"support","approved":true,"external":{"id":"KB-42"}}
    }`
	for _, operation := range []string{"get", "list", "batch"} {
		t.Run(operation, func(t *testing.T) {
			transport := tagTransport(func(_ *http.Request) (*http.Response, error) {
				data := document
				if operation != "get" {
					data = "[" + document + "]"
				}
				body := `{"success":true,"data":` + data + `,"total":1,"page":1,"page_size":20}`
				return &http.Response{
					StatusCode: http.StatusOK, Header: make(http.Header),
					Body: io.NopCloser(strings.NewReader(body)),
				}, nil
			})
			c := NewClient("https://example.test", WithTransport(transport))
			ctx := context.Background()
			var result *Knowledge
			switch operation {
			case "get":
				row, err := c.GetKnowledge(ctx, "doc")
				if err != nil {
					t.Fatal(err)
				}
				result = row
			case "list":
				rows, _, err := c.ListKnowledge(ctx, "kb", 1, 20, "")
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != 1 {
					t.Fatalf("rows=%v", rows)
				}
				result = &rows[0]
			case "batch":
				rows, err := c.GetKnowledgeBatch(ctx, []string{"doc"})
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) != 1 {
					t.Fatalf("rows=%v", rows)
				}
				result = &rows[0]
			}
			body, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			var received, want map[string]json.RawMessage
			if err = json.Unmarshal(body, &received); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal([]byte(document), &want); err != nil {
				t.Fatal(err)
			}
			var tags []Tag
			if err = json.Unmarshal(want["tags"], &tags); err != nil {
				t.Fatal(err)
			}
			want["tags"], err = json.Marshal(tags)
			if err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"tags", "custom_metadata", "tag_id"} {
				var gotValue, wantValue any
				if err = json.Unmarshal(received[field], &gotValue); err != nil {
					t.Fatalf("%s was discarded: %s", field, body)
				}
				if err = json.Unmarshal(want[field], &wantValue); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(gotValue, wantValue) {
					t.Errorf("%s=%v, want %v", field, gotValue, wantValue)
				}
			}
		})
	}
}
