package openaicompletions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/stretchr/testify/require"
)

const jsonSchemaInput = `{
  "type":"object","required":["query","limit"],"additionalProperties":false,
  "properties":{
    "query":{"type":["string","null"],"maxLength":120},
    "type":{"type":"array","items":{"type":["null","string"]}},
    "limit":{"type":"integer","maximum":9007199254740993},
    "filters":{"type":["object","null"],"properties":{"status":{"type":["null","string"]}}},
    "union":{"type":["string","integer","null"]},
    "example":{"type":"object","default":{"type":["string","null"]}}
  }
}`

const nullableSchemaOutput = `{
  "type":"object","required":["query","limit"],"additionalProperties":false,
  "properties":{
    "query":{"type":"string","nullable":true,"maxLength":120},
    "type":{"type":"array","items":{"type":"string","nullable":true}},
    "limit":{"type":"integer","maximum":9007199254740993},
    "filters":{"type":"object","nullable":true,"properties":{"status":{"type":"string","nullable":true}}},
    "union":{"type":["string","integer","null"]},
    "example":{"type":"object","default":{"type":["string","null"]}}
  }
}`

func TestNullableToolSchemaOnWire(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "127.0.0.1")
	raw := json.RawMessage(jsonSchemaInput)
	opts := &api.Options{Tools: []api.Tool{{Function: api.FunctionDef{Name: "find", Parameters: raw}}}}
	msgs := []api.Message{{Role: "user", Content: "Find the record"}}

	received := make(chan json.RawMessage, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Tools []struct {
				Function struct {
					Parameters json.RawMessage
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Tools) != 1 {
			http.Error(w, "missing tool schema", http.StatusBadRequest)
			return
		}
		parameters := body.Tools[0].Function.Parameters
		var queryOnly struct {
			Properties map[string]json.RawMessage
		}
		if err := json.Unmarshal(parameters, &queryOnly); err != nil {
			http.Error(w, "invalid tool parameters", http.StatusBadRequest)
			return
		}
		var query struct{ Type string }
		if err := json.Unmarshal(queryOnly.Properties["query"], &query); err != nil || query.Type != "string" {
			http.Error(w, "type must be a scalar", http.StatusBadRequest)
			return
		}
		received <- parameters
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"done"}}]}`))
	}))
	defer server.Close()

	client := newClient(t, func(c *Config) {
		c.Endpoint.BaseURL = server.URL + "/v1"
		c.Settings.NullableToolSchema = true
	})
	reply, err := client.Chat(context.Background(), msgs, opts)
	require.NoError(t, err)
	require.Equal(t, "done", reply.Content)
	wireSchema := string(<-received)
	require.JSONEq(t, nullableSchemaOutput, wireSchema)
	require.Contains(t, wireSchema, "9007199254740993")

	body, err := newClient(t, nil).BuildRequestBody(msgs, opts, false)
	require.NoError(t, err)
	tools, ok := body["tools"].([]map[string]any)
	require.True(t, ok)
	require.Equal(t, raw, tools[0]["function"].(map[string]any)["parameters"])
	require.Equal(t, jsonSchemaInput, string(opts.Tools[0].Function.Parameters))
}
