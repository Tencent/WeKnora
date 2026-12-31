package utils

import (
	"strings"
	"testing"
)

func TestCleanMarkdownStable(t *testing.T) {
	const safe = "**example** [text](https://example.com)"
	for _, input := range []string{
		safe,
		"java<input>script:",
		"java" + strings.Repeat("java", 14) + strings.Repeat("script:", 15),
	} {
		output := CleanMarkdown(input)
		if CleanMarkdown(output) != output {
			t.Error("sanitization did not reach a stable result")
		}
		for _, pattern := range xssPatterns {
			if pattern.MatchString(output) {
				t.Error("unsafe pattern remains")
			}
		}
		if input == safe && output != safe {
			t.Error("changed supported markup")
		}
	}
}
