package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionListPreservesPinAndForkMetadata(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/sessions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		payload := `{"success":true,"data":[{"id":"fork","is_pinned":true,` +
			`"parent_session_id":"parent","forked_from_message_id":"m1"},` +
			`{"id":"regular","is_pinned":false}],"total":2}`
		if _, err := w.Write([]byte(payload)); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	sessions, total, err := NewClient(server.URL).GetSessionsByTenant(context.Background(), 1, 30)
	if err != nil || total != 2 || len(sessions) != 2 {
		t.Fatalf("list returned %+v, total %d, error %v", sessions, total, err)
	}
	if !sessions[0].IsPinned || sessions[0].ParentSessionID != "parent" || sessions[0].ForkedFromMessageID != "m1" {
		t.Errorf("fork metadata lost: %+v", sessions[0])
	}
	if sessions[1].IsPinned || sessions[1].ParentSessionID != "" {
		t.Errorf("ordinary session changed: %+v", sessions[1])
	}
	encoded, err := json.Marshal(sessions[0])
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["is_pinned"] != true || wire["parent_session_id"] != "parent" || wire["forked_from_message_id"] != "m1" {
		t.Errorf("serialized metadata = %s", encoded)
	}
}
