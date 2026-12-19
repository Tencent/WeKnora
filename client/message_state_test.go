package client

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoadMessagesPreservesRunState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/messages/session-1/load" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"data":[
			{"id":"paused","role":"assistant","is_completed":false,"run_state":"awaiting_input"},
			{"id":"generating","role":"assistant","is_completed":false},
			{"id":"finished","role":"assistant","is_completed":true}
		]}`)
	}))
	defer server.Close()

	messages, err := NewClient(server.URL).LoadMessages(t.Context(), "session-1", 3, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	var history []struct {
		IsCompleted bool    `json:"is_completed"`
		RunState    *string `json:"run_state"`
	}
	if err := json.Unmarshal(encoded, &history); err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("got %d messages, want 3", len(history))
	}
	if history[0].RunState == nil || *history[0].RunState != "awaiting_input" {
		t.Fatalf("paused message lost run_state: %s", encoded)
	}
	if history[0].IsCompleted || history[1].IsCompleted || !history[2].IsCompleted ||
		history[1].RunState != nil || history[2].RunState != nil {
		t.Fatalf("unexpected history states: %s", encoded)
	}
}
