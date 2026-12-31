package utils

import "testing"

func TestNormalizeOriginAndSameOrigin(t *testing.T) {
	cases := []struct {
		prev string
		next string
		same bool
	}{
		{"https://api.openai.com/v1", "https://api.openai.com:443/v2", true},
		{"http://minio.local:80/bucket", "http://MINIO.LOCAL/other", true},
		{"https://api.openai.com/v1", "https://attacker.example/v1", false},
		{"https://api.openai.com/v1", "http://api.openai.com/v1", false},
		{"minio.internal:9000/a", "minio.internal:9000/b", true},
		{"minio.internal:9000", "minio.internal:9001", false},
		{"", "", true},
		{"", "https://api.notion.com/v1", false},
	}
	for _, tc := range cases {
		if got := SameOrigin(tc.prev, tc.next); got != tc.same {
			t.Errorf("SameOrigin(%q, %q) = %v, want %v", tc.prev, tc.next, got, tc.same)
		}
	}
}

func TestMergeOriginBoundSecret(t *testing.T) {
	isPlaceholder := func(s string) bool { return s == "" || s == "***" }

	if got := MergeOriginBoundSecret(true, "***", "stored-key", isPlaceholder); got != "stored-key" {
		t.Fatalf("same destination + placeholder = %q, want stored-key", got)
	}
	if got := MergeOriginBoundSecret(false, "***", "stored-key", isPlaceholder); got != "" {
		t.Fatalf("changed destination + placeholder = %q, want empty", got)
	}
	if got := MergeOriginBoundSecret(false, "", "stored-key", isPlaceholder); got != "" {
		t.Fatalf("changed destination + empty = %q, want empty", got)
	}
	if got := MergeOriginBoundSecret(false, "new-key", "stored-key", isPlaceholder); got != "new-key" {
		t.Fatalf("changed destination + new secret = %q, want new-key", got)
	}
}
