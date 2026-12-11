package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMemoryRetainsReplacementIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
  "success": true,
  "total": 1,
  "data": [
    {
      "id": "new",
      "status": "pending",
      "replaces_id": "old",
      "normalized_key": "database",
      "content": "PostgreSQL"
    }
  ]
}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL)
	exported, exportErr := c.ExportMemory(context.Background())
	if exportErr != nil {
		t.Fatal(exportErr)
	}
	if len(exported.Items) != 1 || exported.Items[0].ReplacesID != "old" ||
		exported.Items[0].NormalizedKey != "database" {
		t.Fatalf("export lost replacement identity: %+v", exported)
	}
	rows, _, err := c.ListMemoryItems(context.Background(), "pending", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	raw, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]interface{}
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"replaces_id": "old", "normalized_key": "database"} {
		if fields[key] != want {
			t.Errorf("%s=%v; want %s", key, fields[key], want)
		}
	}
}
