package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMCPToolRetainsApprovalAndAnnotations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
  "success": true,
  "data": [
    {
      "name": "delete",
      "require_approval": true,
      "annotations": {
        "readOnlyHint": false,
        "destructiveHint": true
      }
    },
    {
      "name": "legacy"
    }
  ]
}`))
	}))
	defer srv.Close()
	rows, err := NewClient(srv.URL).GetMCPServiceTools(context.Background(), "service")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	if rows[1].Annotations != nil || rows[1].RequireApproval {
		t.Fatal("legacy tool gained approval or annotations")
	}
	raw, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]interface{}
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if fields["require_approval"] != true {
		t.Errorf("approval lost: %s", raw)
	}
	hints, ok := fields["annotations"].(map[string]interface{})
	if !ok {
		t.Fatalf("annotations lost: %s", raw)
	}
	if hints["readOnlyHint"] != false || hints["destructiveHint"] != true {
		t.Fatalf("hints changed: %s", raw)
	}
}
