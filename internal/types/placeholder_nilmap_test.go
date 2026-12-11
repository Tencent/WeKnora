package types

import (
	"strings"
	"testing"
)

func TestRenderPromptPlaceholdersNilMapDoesNotPanic(t *testing.T) {
	got := RenderPromptPlaceholders("now={{current_time}}", nil)
	if strings.Contains(got, "{{current_time}}") {
		t.Fatalf("current_time placeholder left unresolved: %q", got)
	}
	if !strings.Contains(got, "now=") {
		t.Fatalf("expected current_time to be filled, got %q", got)
	}
}

func TestRenderPromptPlaceholdersDoesNotMutateCallerMap(t *testing.T) {
	vals := PlaceholderValues{"query": "hi"}
	got := RenderPromptPlaceholders("q={{query}} t={{current_time}}", vals)
	if !strings.Contains(got, "q=hi") {
		t.Fatalf("query not replaced: %q", got)
	}
	if strings.Contains(got, "{{current_time}}") {
		t.Fatalf("current_time placeholder left unresolved: %q", got)
	}
	for _, key := range []string{"current_time", "current_week", "yesterday"} {
		if _, exists := vals[key]; exists {
			t.Fatalf("caller map was mutated with key %q: %v", key, vals)
		}
	}
}
