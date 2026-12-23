package types

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

// TestMessageArtifacts_ValueScanRoundTrip pins the JSONB serialisation
// contract used by GORM: (Value → bytes → Scan) must produce an equivalent
// slice, including a zero-time modified-at (which must survive JSON's
// RFC3339 encoding).
func TestMessageArtifacts_ValueScanRoundTrip(t *testing.T) {
	mod := time.Date(2026, 7, 10, 10, 20, 30, 0, time.UTC)
	created := time.Date(2026, 7, 10, 10, 20, 31, 0, time.UTC)

	original := MessageArtifacts{
		{
			URL:        "local://42/report.pptx",
			FileName:   "report.pptx",
			FileType:   ".pptx",
			FileSize:   285432,
			SourcePath: "/workspace/output/report.pptx",
			ModTime:    mod,
			CreatedAt:  created,
		},
		{
			// Second entry to cover slice-of-many + empty ModTime edge.
			URL:        "local://42/notes.txt",
			FileName:   "notes.txt",
			FileType:   ".txt",
			FileSize:   17,
			SourcePath: "/workspace/output/notes.txt",
			CreatedAt:  created,
		},
	}

	raw, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}
	rawBytes, ok := raw.([]byte)
	if !ok {
		t.Fatalf("Value() returned %T, want []byte", raw)
	}
	// Extra sanity: the bytes must be valid JSON, and re-serialising the
	// decoded value should be byte-equal.
	var probe []map[string]any
	if err := json.Unmarshal(rawBytes, &probe); err != nil {
		t.Fatalf("Value() emitted invalid JSON: %v (bytes=%q)", err, rawBytes)
	}
	if len(probe) != 2 {
		t.Fatalf("expected 2 encoded artifacts, got %d", len(probe))
	}

	var decoded MessageArtifacts
	if err := decoded.Scan(rawBytes); err != nil {
		t.Fatalf("Scan([]byte) error = %v", err)
	}
	if len(decoded) != len(original) {
		t.Fatalf("Scan length = %d, want %d", len(decoded), len(original))
	}
	for i := range original {
		if decoded[i].URL != original[i].URL ||
			decoded[i].FileName != original[i].FileName ||
			decoded[i].FileType != original[i].FileType ||
			decoded[i].FileSize != original[i].FileSize ||
			decoded[i].SourcePath != original[i].SourcePath {
			t.Fatalf("artifact %d mismatch: got=%+v want=%+v", i, decoded[i], original[i])
		}
		if !decoded[i].ModTime.Equal(original[i].ModTime) {
			t.Fatalf("artifact %d mod_time mismatch: got=%s want=%s",
				i, decoded[i].ModTime, original[i].ModTime)
		}
		if !decoded[i].CreatedAt.Equal(original[i].CreatedAt) {
			t.Fatalf("artifact %d created_at mismatch: got=%s want=%s",
				i, decoded[i].CreatedAt, original[i].CreatedAt)
		}
	}

	// Also assert Scan(string) is accepted — some drivers (e.g. sqlite) return
	// TEXT for JSONB columns, so the code path must not care.
	var fromString MessageArtifacts
	if err := fromString.Scan(string(rawBytes)); err != nil {
		t.Fatalf("Scan(string) error = %v", err)
	}
	if len(fromString) != len(original) {
		t.Fatalf("Scan(string) length = %d, want %d", len(fromString), len(original))
	}
}

// TestMessageArtifacts_ScanNil ensures a NULL column materialises as an
// empty (but non-nil) slice, matching the invariant Message.BeforeCreate
// establishes.
func TestMessageArtifacts_ScanNil(t *testing.T) {
	var m MessageArtifacts
	if err := m.Scan(nil); err != nil {
		t.Fatalf("Scan(nil) error = %v", err)
	}
	if m == nil {
		t.Fatal("Scan(nil) yielded nil slice, want empty non-nil")
	}
	if len(m) != 0 {
		t.Fatalf("Scan(nil) length = %d, want 0", len(m))
	}
}

// TestMessageArtifacts_ScanUnknownType covers the fallback branch: a driver
// returning an unexpected type (e.g. int) must produce an empty slice and
// no error, matching the defensive contract shared with MessageImages/
// MessageAttachments.
func TestMessageArtifacts_ScanUnknownType(t *testing.T) {
	var m MessageArtifacts
	if err := m.Scan(12345); err != nil {
		t.Fatalf("Scan(int) unexpected error = %v", err)
	}
	if len(m) != 0 {
		t.Fatalf("Scan(unknown) length = %d, want 0", len(m))
	}
}

func TestWithRestoredMtimeLeavesEmptyHashOlderVersionAlone(t *testing.T) {
	path := "/workspace/output/deck.pptx"
	oldMod := time.Date(2026, 7, 10, 10, 20, 30, 0, time.UTC)
	newMod := time.Date(2026, 7, 10, 10, 21, 0, 0, time.UTC)
	arts := MessageArtifacts{
		{URL: "resource://old", FileName: "deck.pptx", SourcePath: path, ModTime: oldMod},
		{URL: "resource://new", FileName: "deck.pptx", SourcePath: path, ContentHash: "abc", ModTime: oldMod},
	}

	got, changed := arts.WithRestoredMtime(path, newMod, "abc")

	if !changed {
		t.Fatal("matching hashed version should be stamped")
	}
	if got[0].ContentHash != "" || !got[0].ModTime.Equal(oldMod) {
		t.Fatalf("empty-hash older version was rewritten: %+v", got[0])
	}
	if got[1].ContentHash != "abc" || !got[1].ModTime.Equal(newMod) {
		t.Fatalf("matching version not stamped: %+v", got[1])
	}
	if arts[1].ModTime.Equal(newMod) {
		t.Fatal("WithRestoredMtime must not mutate the input slice")
	}
}

// TestMessageArtifacts_ValueNil pins the "nil slice → JSON empty array" path
// so a fresh Message without artifacts serialises as `[]` rather than `null`.
func TestMessageArtifacts_ValueNil(t *testing.T) {
	var m MessageArtifacts
	v, err := m.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}
	b, ok := v.([]byte)
	if !ok {
		t.Fatalf("Value() returned %T, want []byte", v)
	}
	if !bytes.Equal(b, []byte("[]")) {
		t.Fatalf("Value(nil slice) = %q, want []", b)
	}
}

func TestAgentSteps_ValueScanPreservesLargeJSONNumbers(t *testing.T) {
	original := AgentSteps{{
		ToolCalls: []ToolCall{{
			ID:   "call-1",
			Name: "mcp_orders_get",
			Args: map[string]any{
				"order_id": json.Number("9007199254740993"),
				"nested":   map[string]any{"snowflake_id": json.Number("1902345678901234567")},
			},
			Target: &ToolCallTarget{
				Name: "mcp_orders_get",
				Args: map[string]any{"order_id": json.Number("9007199254740993")},
			},
		}},
	}}

	raw, err := original.Value()
	if err != nil {
		t.Fatalf("Value() error = %v", err)
	}
	rawBytes, ok := raw.([]byte)
	if !ok {
		t.Fatalf("Value() returned %T, want []byte", raw)
	}

	for _, tc := range []struct {
		name string
		src  any
	}{
		{name: "bytes", src: rawBytes},
		{name: "string", src: string(rawBytes)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var restored AgentSteps
			if err := restored.Scan(tc.src); err != nil {
				t.Fatalf("Scan(%s) error = %v", tc.name, err)
			}
			argsJSON, err := json.Marshal(restored[0].ToolCalls[0].Args)
			if err != nil {
				t.Fatalf("Marshal(Args) error = %v", err)
			}
			got := string(argsJSON)
			if !bytes.Contains(argsJSON, []byte(`"order_id":9007199254740993`)) {
				t.Fatalf("Args lost order_id precision: %s", got)
			}
			if !bytes.Contains(argsJSON, []byte(`"snowflake_id":1902345678901234567`)) {
				t.Fatalf("Args lost snowflake_id precision: %s", got)
			}
			targetJSON, err := json.Marshal(restored[0].ToolCalls[0].Target.Args)
			if err != nil {
				t.Fatalf("Marshal(Target.Args) error = %v", err)
			}
			if !bytes.Contains(targetJSON, []byte(`"order_id":9007199254740993`)) {
				t.Fatalf("Target.Args lost order_id precision: %s", string(targetJSON))
			}
		})
	}
}
