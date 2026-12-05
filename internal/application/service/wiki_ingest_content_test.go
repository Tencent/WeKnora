package service

import (
	"strings"
	"testing"
)

// Regression test for #4538: wiki ingest silently discarded everything past
// the first 32768 characters of a document, so entities that only appear in
// the tail never entered the Wiki. The limiter must sample head, middle and
// tail instead of keeping only the head.
func TestLimitWikiIngestContentKeepsTail(t *testing.T) {
	head := "HEAD-MARKER-" + strings.Repeat("a", 100)
	middle := "MIDDLE-MARKER-" + strings.Repeat("b", 100)
	tail := "TAIL-MARKER-" + strings.Repeat("c", 100)
	filler := strings.Repeat("x", maxContentForWiki)
	content := head + filler + middle + filler + tail
	if got := len([]rune(content)); got <= maxContentForWiki {
		t.Fatalf("test fixture is too short: %d runes, want > %d", got, maxContentForWiki)
	}

	limited := limitWikiIngestContent(content)
	if got := len([]rune(limited)); got > maxContentForWiki {
		t.Fatalf("limited content is %d runes, want <= %d", got, maxContentForWiki)
	}
	for _, want := range []string{"HEAD-MARKER", "MIDDLE-MARKER", "TAIL-MARKER"} {
		if !strings.Contains(limited, want) {
			t.Errorf("limited content lost %s; got %d runes starting %q", want, len([]rune(limited)), limited[:80])
		}
	}
	if !strings.Contains(limited, "[...content omitted...]") {
		t.Errorf("limited content should mark the skipped spans, got %q", limited[:120])
	}
}

func TestLimitWikiIngestContentKeepsShortContent(t *testing.T) {
	content := strings.Repeat("short content. ", 100)
	if got := limitWikiIngestContent(content); got != content {
		t.Errorf("short content must pass through unchanged, got %d runes want %d",
			len([]rune(got)), len([]rune(content)))
	}
}
