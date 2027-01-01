package client

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAgentStreamPreservesQueryIdentifiers(t *testing.T) {
	const stream = `data: {"response_type":"agent_query","done":true,` +
		`"session_id":"sess_123","assistant_message_id":"msg_456",` +
		`"data":{"session_id":"sess_123","assistant_message_id":"msg_456"}}` + "\n\n" +
		`data: {"response_type":"complete","done":true}` + "\n\n"
	var events []map[string]json.RawMessage
	client := NewClient("")
	err := client.processAgentSSEStream(strings.NewReader(stream), func(event *AgentStreamResponse) error {
		encoded, err := json.Marshal(event)
		if err != nil {
			return err
		}
		var wire map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &wire); err != nil {
			return err
		}
		events = append(events, wire)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2", len(events))
	}
	for field, want := range map[string]string{
		"session_id":           `"sess_123"`,
		"assistant_message_id": `"msg_456"`,
	} {
		if got := string(events[0][field]); got != want {
			t.Errorf("agent_query %s = %q, want %s", field, got, want)
		}
		if _, present := events[1][field]; present {
			t.Errorf("complete event includes %s", field)
		}
	}
}
