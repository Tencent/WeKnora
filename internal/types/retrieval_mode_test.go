package types

import "testing"

func TestParseRetrievalMode(t *testing.T) {
	for _, valid := range []string{"", "vector", "keyword", "hybrid", "wiki", "graph", "multimodal"} {
		mode, err := ParseRetrievalMode(valid)
		if err != nil {
			t.Fatalf("ParseRetrievalMode(%q) unexpected error: %v", valid, err)
		}
		if string(mode) != valid {
			t.Fatalf("ParseRetrievalMode(%q) = %q", valid, mode)
		}
	}
	for _, invalid := range []string{"vec", "VECTOR", "semantic", "fulltext", " "} {
		if _, err := ParseRetrievalMode(invalid); err == nil {
			t.Fatalf("ParseRetrievalMode(%q) expected error", invalid)
		}
	}
}

func TestRetrievalModeRequiresAgentMode(t *testing.T) {
	for _, mode := range []RetrievalMode{RetrievalModeWiki, RetrievalModeGraph} {
		if !mode.RequiresAgentMode() {
			t.Fatalf("%s should require agent mode", mode)
		}
	}
	modes := []RetrievalMode{
		"", RetrievalModeVector, RetrievalModeKeyword, RetrievalModeHybrid, RetrievalModeMultimodal,
	}
	for _, mode := range modes {
		if mode.RequiresAgentMode() {
			t.Fatalf("%s should not require agent mode", mode)
		}
	}
}
