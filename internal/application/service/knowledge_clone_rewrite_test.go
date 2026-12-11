package service

import (
	"fmt"
	"strings"
	"testing"
)

func TestRewriteContentImageURLsDoesNotRewriteDestinations(t *testing.T) {
	content := "![first](resource://source-long) ![second](resource://source)"
	cache := map[string]string{
		"resource://source-long": "resource://source",
		"resource://source":      "resource://destination",
	}
	want := "![first](resource://source) ![second](resource://destination)"
	if got := newContentImageReplacer(cache).Replace(content); got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
}

func TestRewriteContentImageURLsPrefixAndNoop(t *testing.T) {
	cache := map[string]string{
		"resource://a": "resource://x", "resource://a-long": "resource://y", "": "bad", "same": "same",
	}
	got := newContentImageReplacer(cache).Replace("resource://a-long resource://a same")
	if got != "resource://y resource://x same" {
		t.Fatal(got)
	}
}

func BenchmarkRewriteContentImageURLsBatch(b *testing.B) {
	cache := make(map[string]string, 100)
	for i := range 100 {
		cache[fmt.Sprintf("resource://source-%03d", i)] = fmt.Sprintf("resource://target-%03d", i)
	}
	content := strings.Repeat("Some content ![](resource://source-042) text. ", 100)
	b.ReportAllocs()
	for b.Loop() {
		replacer := newContentImageReplacer(cache)
		for range 200 {
			_ = replacer.Replace(content)
		}
	}
}
