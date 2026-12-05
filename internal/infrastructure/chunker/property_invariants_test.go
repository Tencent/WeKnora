package chunker

import (
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// The Chunk doc comment promises that Content is exactly the source text
// between Start and End (rune offsets), and that document reconstruction
// relies on it. The table tests in splitter_test.go pin hand-picked inputs;
// these cases cover the shapes that make offset arithmetic drift - multi-byte
// runes, surrogate-pair emoji, family emoji (ZWJ), CRLF, and zero-width
// characters - for the configurations a knowledge base can actually submit.

func propertyInputs() []string {
	return []string{
		"",
		"a",
		"hello world",
		strings.Repeat("中文内容测试。", 300),
		strings.Repeat("🙂👍🏽👨‍👩‍👧‍👦", 120),
		"line1\r\nline2\r\nline3\r\n" + strings.Repeat("x\r\n", 400),
		"# 标题\n\n" + strings.Repeat("段落内容。", 200) + "\n\n## 二级\n" + strings.Repeat("另一段。", 200),
		"\u200b\u200b\u200b zero width " + strings.Repeat("a", 900),
		strings.Repeat("\n\n\n\n", 200) + "tail",
		"```go\nfunc main() {\n\tprintln(\"hi\")\n}\n```\n" + strings.Repeat("after code. ", 100),
		strings.Repeat("a", 5000),
	}
}

func propertyConfigs() []SplitterConfig {
	return []SplitterConfig{
		{ChunkSize: 512, ChunkOverlap: 80},
		{ChunkSize: 100, ChunkOverlap: 0},
		{ChunkSize: 64, ChunkOverlap: 16},
		{ChunkSize: 512, ChunkOverlap: 80, Strategy: "legacy"},
	}
}

func TestSplitOffsetsMatchContent(t *testing.T) {
	for ci, cfg := range propertyConfigs() {
		for ii, in := range propertyInputs() {
			src := []rune(in)
			for _, ch := range Split(in, cfg) {
				if ch.Start < 0 || ch.End > len(src) || ch.Start > ch.End {
					t.Fatalf("cfg%d in%d: offsets [%d,%d) outside 0..%d", ci, ii, ch.Start, ch.End, len(src))
				}
				if got := string(src[ch.Start:ch.End]); got != ch.Content {
					t.Fatalf("cfg%d in%d: [%d,%d) is %q, chunk says %q", ci, ii, ch.Start, ch.End, got, ch.Content)
				}
				if span, runes := ch.End-ch.Start, utf8.RuneCountInString(ch.Content); span != runes {
					t.Fatalf("cfg%d in%d: span %d != %d runes", ci, ii, span, runes)
				}
			}
		}
	}
}

// Overlap means a chunk may start before the previous one ends; it must never
// mean visible text falls between two chunks.
func TestSplitCoversAllVisibleText(t *testing.T) {
	for ci, cfg := range propertyConfigs() {
		for ii, in := range propertyInputs() {
			src := []rune(in)
			covered := make([]bool, len(src))
			for _, ch := range Split(in, cfg) {
				for i := ch.Start; i < ch.End; i++ {
					covered[i] = true
				}
			}
			for i, r := range src {
				if !covered[i] && !unicode.IsSpace(r) {
					t.Fatalf("cfg%d in%d: rune %d %q covered by no chunk", ci, ii, i, r)
				}
			}
		}
	}
}

// A knowledge-base form accepts any chunk size and overlap, including values
// where they meet or cross. Those must terminate and still keep the offset
// invariant rather than loop or panic.
func TestSplitTerminatesForDegenerateConfigs(t *testing.T) {
	text := strings.Repeat("段落内容测试。", 100)
	for _, cfg := range []SplitterConfig{
		{ChunkSize: 100, ChunkOverlap: 100},
		{ChunkSize: 100, ChunkOverlap: 150},
		{ChunkSize: 50, ChunkOverlap: 1000},
		{ChunkSize: 1, ChunkOverlap: 1},
		{ChunkSize: 0, ChunkOverlap: 0},
	} {
		done := make(chan []Chunk, 1)
		go func(c SplitterConfig) { done <- Split(text, c) }(cfg)
		select {
		case chunks := <-done:
			src := []rune(text)
			for _, ch := range chunks {
				if got := string(src[ch.Start:ch.End]); got != ch.Content {
					t.Fatalf("cfg %+v: content mismatch [%d,%d)", cfg, ch.Start, ch.End)
				}
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("cfg %+v: Split did not return", cfg)
		}
	}
}

// A seeded random walk over the runes that break byte-oriented slicing:
// whitespace runs, CJK, emoji with modifiers, and zero-width characters.
func TestSplitRandomInputsKeepOffsets(t *testing.T) {
	alphabet := []rune("a \n\t。，🙂👍🏽中\u200b\u00a0-.!?#\r\n")
	rng := rand.New(rand.NewSource(7))
	for iter := 0; iter < 500; iter++ {
		var sb strings.Builder
		for i := 0; i < rng.Intn(3000); i++ {
			sb.WriteRune(alphabet[rng.Intn(len(alphabet))])
		}
		in := sb.String()
		src := []rune(in)
		cfg := SplitterConfig{ChunkSize: 16 + rng.Intn(500), ChunkOverlap: rng.Intn(64)}
		for _, ch := range Split(in, cfg) {
			if got := string(src[ch.Start:ch.End]); got != ch.Content {
				t.Fatalf("iter %d cfg %+v: content mismatch [%d,%d)", iter, cfg, ch.Start, ch.End)
			}
		}
	}
}
