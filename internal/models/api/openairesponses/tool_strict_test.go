package openairesponses

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
)

// The Responses API defaults function tools to strict mode, which makes every
// property required. Chat Completions does not, so the flag must be sent.
func TestBuildRequestBodyToolsAreNotStrict(t *testing.T) {
	c := newTestClient(t, nil, false)
	opts := &api.Options{Tools: []api.Tool{{
		Type: "function",
		Function: api.FunctionDef{
			Name: "search",
			Parameters: json.RawMessage(`{"type":"object","properties":` +
				`{"query":{"type":"string"},"limit":{"type":"integer"}},"required":["query"]}`),
		},
	}}}
	body, err := c.BuildRequestBody([]api.Message{{Role: "user", Content: "hi"}}, opts, false)
	if err != nil {
		t.Fatalf("BuildRequestBody: %v", err)
	}
	tools, _ := roundTrip(t, body)["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v, want one entry", tools)
	}
	tool, _ := tools[0].(map[string]any)
	if strict, ok := tool["strict"].(bool); !ok || strict {
		t.Fatalf("strict = %v, want explicit false", tool["strict"])
	}
}
