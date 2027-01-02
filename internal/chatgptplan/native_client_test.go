package chatgptplan

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openairesponses"
)

// Exercise the real WeKnora protocol client without network access or quota.
func TestNativeResponsesClient(t *testing.T) {
	store, err := NewStore(t.TempDir(), testOrigin, "", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	acc := activeAccount(t, store)
	acc.a.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		var q question
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		if q.Model != "sample" || q.Store || !q.Stream ||
			q.Instructions != "Use only the supplied passage." || len(q.Input) != 1 {
			t.Error("unexpected Responses request")
		}
		return fixture(200, completed), nil
	})}
	id := acc.State().ModelID
	client := openairesponses.New(openairesponses.Config{Endpoint: api.Endpoint{
		BaseURL: BaseURL, Model: ModelAlias, ModelID: id, Client: acc.Client(id),
	}})
	messages := []api.Message{
		{Role: "system", Content: "Use only the supplied passage."},
		{Role: "user", Content: "Reply OK."},
	}
	result, err := client.Chat(t.Context(), messages, &api.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result.Content != "OK" {
		t.Fatal("invalid non-streaming answer")
	}
	stream, err := client.ChatStream(t.Context(), messages, &api.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var answer strings.Builder
	for item := range stream {
		if item.StreamCause != nil {
			t.Fatal(item.StreamCause)
		}
		answer.WriteString(item.Content)
	}
	if answer.String() != "OK" {
		t.Fatalf("unexpected stream %q", answer.String())
	}
}

// Exercise the actual Responses client's encoding, function call decoding,
// and the next stateless turn, without network access or personal credits.
func TestAgentFunctionRoundTrip(t *testing.T) {
	store, err := NewStore(t.TempDir(), testOrigin, "", make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	acc := activeAccount(t, store)
	calls := 0
	acc.a.http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		var q question
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		if len(q.Tools) != 0 || len(q.Input) < 2 || q.Store || !q.Stream ||
			q.Input[0]["type"] != "additional_tools" || q.Input[0]["role"] != "developer" {
			t.Fatal("missing local function definitions")
		}
		definitions, _ := json.Marshal(q.Input[0]["tools"])
		if !strings.Contains(string(definitions), `"name":"lookup"`) {
			t.Fatal("missing lookup tool")
		}
		if calls == 1 {
			return fixture(200, `data: {"type":"response.completed","response":{"status":"completed","output":[`+
				`{"type":"function_call","call_id":"call_1","name":"lookup","arguments":"{}"}]}}`+"\n\n"), nil
		}
		if len(q.Input) != 4 || q.Input[2]["type"] != "function_call" || q.Input[3]["type"] != "function_call_output" ||
			q.Input[3]["call_id"] != "call_1" || q.Input[3]["output"] != "found" {
			t.Fatal("tool history missing")
		}
		return fixture(200, completed), nil
	})}
	id := acc.State().ModelID
	client := openairesponses.New(openairesponses.Config{Endpoint: api.Endpoint{
		BaseURL: BaseURL, Model: ModelAlias, ModelID: id, Client: acc.Client(id),
	}})
	opts := &api.Options{Tools: []api.Tool{{Type: "function", Function: api.FunctionDef{
		Name: "lookup", Description: "Search local data",
		Parameters: json.RawMessage(`{"type":"object","properties":{}}`),
	}}}, ToolChoice: "auto"}
	msgs := []api.Message{{Role: "user", Content: "Use lookup"}}
	first, err := client.Chat(t.Context(), msgs, opts)
	if err != nil || len(first.ToolCalls) != 1 || first.ToolCalls[0].Function.Name != "lookup" {
		t.Fatalf("function request failed: %v", err)
	}
	call := first.ToolCalls[0]
	msgs = append(msgs, api.Message{Role: "assistant", ToolCalls: []api.ToolCall{{
		ID: call.ID, Type: call.Type,
		Function: api.FunctionCall{Name: call.Function.Name, Arguments: call.Function.Arguments},
	}}}, api.Message{
		Role: "tool", ToolCallID: first.ToolCalls[0].ID, Name: "lookup", Content: "found",
	})
	last, err := client.Chat(t.Context(), msgs, opts)
	if err != nil || calls != 2 || last.Content != "OK" {
		t.Fatalf("follow-up failed: %v", err)
	}
}
