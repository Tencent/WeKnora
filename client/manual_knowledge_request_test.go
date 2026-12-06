package client

import (
	"encoding/json"
	"testing"
)

func decodeRequestFields(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	return fields
}

// The server publishes a manual entry when status=publish and otherwise keeps
// it as a draft. The SDK request must carry that field, plus the per-entry
// parse overrides, instead of silently creating an unindexed draft.
func TestCreateManualKnowledgeRequestCarriesStatusAndProcessConfig(t *testing.T) {
	fields := decodeRequestFields(t, CreateManualKnowledgeRequest{
		Title: "Runbook", Content: "restart steps", Status: "publish",
		ProcessConfig: &KnowledgeProcessOverrides{
			ChunkingConfig: &ChunkingConfig{ChunkSize: 512, TokenLimit: 128},
		},
	})

	if string(fields["status"]) != `"publish"` {
		t.Fatalf("status = %s, want publish", fields["status"])
	}
	var process map[string]json.RawMessage
	if err := json.Unmarshal(fields["process_config"], &process); err != nil {
		t.Fatalf("process_config was dropped: %s", fields["process_config"])
	}
	var chunking map[string]json.RawMessage
	if err := json.Unmarshal(process["chunking_config"], &chunking); err != nil {
		t.Fatalf("chunking_config was dropped: %s", process["chunking_config"])
	}
	if string(chunking["chunk_size"]) != "512" || string(chunking["token_limit"]) != "128" {
		t.Fatalf("chunking override lost: %v", chunking)
	}
}

func TestManualKnowledgeRequestOmitsUnsetStatusAndProcessConfig(t *testing.T) {
	for name, fields := range map[string]map[string]json.RawMessage{
		"create": decodeRequestFields(t, CreateManualKnowledgeRequest{Title: "t", Content: "c"}),
		"update": decodeRequestFields(t, UpdateManualKnowledgeRequest{Title: "t", Content: "c"}),
	} {
		t.Run(name, func(t *testing.T) {
			for _, field := range []string{"status", "process_config"} {
				if _, present := fields[field]; present {
					t.Fatalf("%s should stay unset: %s", field, fields[field])
				}
			}
		})
	}
}

// Publishing a draft requires the server's status= publish on the update path;
// the SDK used to send only title/content.
func TestUpdateManualKnowledgeRequestCarriesStatus(t *testing.T) {
	fields := decodeRequestFields(t, UpdateManualKnowledgeRequest{
		Title: "Runbook", Content: "restart steps", Status: "publish",
	})
	if string(fields["status"]) != `"publish"` {
		t.Fatalf("status = %s, want publish", fields["status"])
	}
}
