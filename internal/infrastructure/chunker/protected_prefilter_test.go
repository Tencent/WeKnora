package chunker

import (
	"cmp"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// referenceProtectedSpans is the scan without the literal gate: every pattern
// runs over the whole text. protectedSpans must return exactly the same spans,
// only skipping patterns that cannot match.
func referenceProtectedSpans(text string) []span {
	var all []span
	for _, pat := range protectedPatterns {
		for _, loc := range pat.pattern.FindAllStringIndex(text, -1) {
			if loc[1]-loc[0] > 0 {
				all = append(all, span{start: loc[0], end: loc[1]})
			}
		}
	}
	if len(all) == 0 {
		return nil
	}
	slices.SortFunc(all, func(a, b span) int {
		if a.start != b.start {
			return cmp.Compare(a.start, b.start)
		}
		return cmp.Compare(b.end, a.end)
	})
	var result []span
	lastEnd := 0
	for _, m := range all {
		if m.start >= lastEnd {
			result = append(result, m)
			lastEnd = m.end
		}
	}
	return result
}

// TestProtectedPatternsRequiredLiteralIsNecessary pins the invariant the
// prefilter relies on: a pattern may only be skipped when its required literal
// is absent, so every match must contain that literal. Adding a pattern
// without a correct literal would silently drop spans; fail loudly instead.
func TestProtectedPatternsRequiredLiteralIsNecessary(t *testing.T) {
	corpus := []string{
		"",
		"plain prose without any markdown at all",
		"中文纯文本，没有任何竖线，也没有反引号。乳腺 MRI 分子分型。",
		"$single dollar$ and a lone backtick `",
		"| a | b |\n| --- | --- |\n| 1 | 2 |\n",
		"|only|rows|\n|second|row|\n",
		"  | indented | table |\n  | --- | --- |\n  | x | y |\n",
		"| no separator here |\n",
		"text with | a pipe but no table",
		"see [link](https://example.com/a) and ![img](x.png)",
		"[label with space](dest)",
		"inline `code` span",
		"`unterminated",
		"```go\nfunc main() {}\n```\n",
		"```\nno language\n```\n",
		"$$\nE = mc^2\n$$\n",
		"$not block math$",
		"mismatched ]( paren [",
		"a$$b$$c [x](y) `z` | w |\n| --- | --- |\n```\nq\n```\n",
	}
	for i, pat := range protectedPatterns {
		if pat.required == "" {
			t.Errorf("pattern %d (%s) has no required literal; every protected pattern must declare one",
				i, pat.pattern)
			continue
		}
		for _, text := range corpus {
			locs := pat.pattern.FindAllStringIndex(text, -1)
			if len(locs) == 0 {
				continue
			}
			if !strings.Contains(text, pat.required) {
				t.Errorf("pattern %d (%s) matched %q but required literal %q is absent from the text",
					i, pat.pattern, text, pat.required)
			}
			for _, loc := range locs {
				if !strings.Contains(text[loc[0]:loc[1]], pat.required) {
					t.Errorf("pattern %d (%s) match %q lacks required literal %q",
						i, pat.pattern, text[loc[0]:loc[1]], pat.required)
				}
			}
		}
	}
}

// TestProtectedPatternMayMatchNeverDropsAMatch is the gate's contract: if
// mayMatch is false, the regexp must not match at all.
func TestProtectedPatternMayMatchNeverDropsAMatch(t *testing.T) {
	docs := []string{
		"",
		"plain prose, no punctuation at all",
		"中文无标记文本。\n第二行。",
		"$notmath$ [notlink] (paren) code without ticks",
		"| table | without | separator |",
	}
	for i, pat := range protectedPatterns {
		for _, doc := range docs {
			if pat.mayMatch(doc) {
				continue
			}
			if locs := pat.pattern.FindAllStringIndex(doc, -1); len(locs) != 0 {
				t.Errorf("pattern %d (%s) matched %v in %q although mayMatch reported false (required=%q)",
					i, pat.pattern, locs, doc, pat.required)
			}
		}
	}
}

// TestProtectedSpansPrefilterIsTransparent checks that skipping patterns via
// the literal gate returns byte-for-byte the same spans as scanning all
// patterns, over hand-written and randomly assembled documents.
func TestProtectedSpansPrefilterIsTransparent(t *testing.T) {
	docs := []string{
		"",
		"  \n\t\n",
		"A paragraph.\n\nAnother paragraph with a much longer body of prose that will\n" +
			"need to be split across several chunks.\n",
		strings.Repeat("plain text line without markup\n", 200),
		"# Heading\n\n| col1 | col2 |\n|------|------|\n| a    | b    |\n\nAfter table.\n",
		"```python\nprint('hi')\n```\n\n`inline` and [a](b) and ![c](d)\n",
		"$$\n\\int_0^1 x\\,dx\n$$\n\nBody text.\n",
		"中文段落。\n\n| 列一 | 列二 |\n| --- | --- |\n| 甲 | 乙 |\n\n结尾。\n",
		"stray [ bracket with no link\n",
		"pipe | in | prose only\n",
		"| a | `b` |\n| --- | --- |\n[link](x) ![img](y) $$z$$ ```\ncode\n```\n",
	}
	// Deterministic pseudo-random combinations of Markdown fragments make it
	// far more likely that a pattern fires near a literal that only some
	// patterns require.
	fragments := []string{
		"paragraph text", " ", "\n", "\n\n", "|", " | ", "---", "`", "```",
		"$", "$$", "[", "]", "(", ")", "![", "](", "链接", "代码", "表格",
	}
	rng := rand.New(rand.NewSource(20261208))
	for n := 0; n < 500; n++ {
		var sb strings.Builder
		for k := 0; k < 1+rng.Intn(24); k++ {
			sb.WriteString(fragments[rng.Intn(len(fragments))])
		}
		docs = append(docs, sb.String())
	}

	for _, doc := range docs {
		got := protectedSpans(doc)
		want := referenceProtectedSpans(doc)
		if len(got) != len(want) {
			t.Fatalf("span count mismatch for %q: got %d want %d\n got=%v\nwant=%v",
				doc, len(got), len(want), got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("span %d mismatch for %q: got %+v want %+v", i, doc, got[i], want[i])
			}
		}
	}
}

// plainProseDocument builds n bytes of prose with no Markdown syntax at all:
// the shape of text extracted from a PDF or a transcript.
func plainProseDocument(minBytes int) string {
	line := "乳腺磁共振成像用于评估分子分型，本文对队列进行了系统分析。\n"
	var sb strings.Builder
	for sb.Len() < minBytes {
		sb.WriteString(line)
	}
	return sb.String()
}

// BenchmarkProtectedSpansPlainProse measures the scan on text that cannot
// match either table pattern. Before the gate those two patterns ran at
// ~70 MB/s over the whole document and dominated the scan.
func BenchmarkProtectedSpansPlainProse(b *testing.B) {
	doc := plainProseDocument(4 << 20)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if got := protectedSpans(doc); len(got) != 0 {
			b.Fatalf("expected no protected spans, got %d", len(got))
		}
	}
}

// BenchmarkSplitTextPlainProse measures the end-to-end cost on the same
// document, which is what an ingest of a 4 MB PDF-to-text file pays.
func BenchmarkSplitTextPlainProse(b *testing.B) {
	doc := plainProseDocument(4 << 20)
	cfg := DefaultConfig()
	cfg.ChunkSize = 512
	cfg.ChunkOverlap = 50
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if chunks := SplitText(doc, cfg); len(chunks) == 0 {
			b.Fatal("no chunks")
		}
	}
}
