package chunker

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
)

// legacySplitBySeparators is the previous implementation, kept as a reference
// for the piece order and boundaries. The sized splitter must return exactly
// the same pieces, with each rune count precomputed.
func legacySplitBySeparators(text string, separators []string, chunkSize int) []string {
	if text == "" || len(separators) == 0 {
		return []string{text}
	}
	if chunkSize > 0 && runeLen(text) <= chunkSize {
		return []string{text}
	}

	for i, sep := range separators {
		if sep == "" {
			continue
		}
		re := regexp.MustCompile("(" + regexp.QuoteMeta(sep) + ")")
		splits := re.Split(text, -1)
		matches := re.FindAllString(text, -1)
		if len(matches) == 0 {
			continue
		}

		var pieces []string
		for j, s := range splits {
			if s != "" {
				pieces = append(pieces, s)
			}
			if j < len(matches) && matches[j] != "" {
				pieces = append(pieces, matches[j])
			}
		}
		if len(pieces) <= 1 {
			continue
		}

		var out []string
		remaining := separators[i+1:]
		for _, p := range pieces {
			if chunkSize > 0 && runeLen(p) > chunkSize && len(remaining) > 0 {
				out = append(out, legacySplitBySeparators(p, remaining, chunkSize)...)
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	return []string{text}
}

func assertSizedPiecesMatchLegacy(t *testing.T, text string, separators []string, chunkSize int) {
	t.Helper()
	got := splitBySeparators(text, separators, chunkSize)
	want := legacySplitBySeparators(text, separators, chunkSize)
	if len(got) != len(want) {
		t.Fatalf("splitBySeparators(%q, %v, %d): got %d pieces, want %d",
			text, separators, chunkSize, len(got), len(want))
	}
	var joined strings.Builder
	for i, p := range got {
		if p.text != want[i] {
			t.Fatalf("splitBySeparators(%q, %v, %d): piece %d = %q, want %q",
				text, separators, chunkSize, i, p.text, want[i])
		}
		if p.runeLen != runeLen(p.text) {
			t.Fatalf("splitBySeparators(%q, %v, %d): piece %d %q has runeLen %d, want %d",
				text, separators, chunkSize, i, p.text, p.runeLen, runeLen(p.text))
		}
		joined.WriteString(p.text)
	}
	if joined.String() != text {
		t.Fatalf("splitBySeparators(%q, %v, %d): pieces join to %q",
			text, separators, chunkSize, joined.String())
	}
}

func TestSplitBySeparatorsMatchesLegacySplitting(t *testing.T) {
	docs := []string{
		"",
		"abc",
		"a\n\nb\n\nc",
		"a\nb\nc",
		"这是一段中文，包含句子。还有\n换行与\n\n段落。",
		"mixed 中文 mixed. ASCII sentence. Another😀line\n\nend",
		"| a | b |\n| --- | --- |\n| 1 | 2 |\n",
		"```go\nfmt.Println(\"中文\")\n```\n尾段。",
	}
	separatorSets := [][]string{
		{"\n\n", "\n", "。"},
		{"\n", "。"},
		{". ", "\n"},
		{"|", "\n"},
		{"", "\n"},
		{"😀"},
	}
	for _, doc := range docs {
		for _, seps := range separatorSets {
			for _, size := range []int{0, 3, 12, 64} {
				assertSizedPiecesMatchLegacy(t, doc, seps, size)
			}
		}
	}
}

func TestSplitBySeparatorsMatchesLegacyOnRandomText(t *testing.T) {
	rng := rand.New(rand.NewSource(20261224))
	alphabet := []string{"a", "b", "中", "文", "\n", "。", " ", "😀", "|", ".", "`"}
	separatorSets := [][]string{
		{"\n\n", "\n", "。"},
		{"\n", "。", ". "},
		{"中", "。"},
		{"|", "\n"},
	}
	for i := 0; i < 200; i++ {
		var sb strings.Builder
		for n := rng.Intn(240); n > 0; n-- {
			sb.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		doc := sb.String()
		assertSizedPiecesMatchLegacy(t, doc, separatorSets[rng.Intn(len(separatorSets))], rng.Intn(40))
	}
}

func TestSplitUnitsCarryRuneLength(t *testing.T) {
	text := "# 标题\n正文段落，包含 `inline code` 与公式 $$a+b$$。\n\n" +
		"| 列一 | 列二 |\n| --- | --- |\n| 数据 | 😀 |\n\n" +
		"```go\nfunc main() { println(\"你好\") }\n```\n\n结尾段落。"
	protected := protectedSpans(text)
	units := buildUnitsWithProtection(text, protected, []string{"\n\n", "\n", "。"}, 24)

	var joined strings.Builder
	for i, u := range units {
		if u.runeLen != runeLen(u.text) {
			t.Fatalf("unit[%d] %q runeLen = %d, want %d", i, u.text, u.runeLen, runeLen(u.text))
		}
		if u.end-u.start != u.runeLen {
			t.Fatalf("unit[%d] %q span [%d,%d) != runeLen %d", i, u.text, u.start, u.end, u.runeLen)
		}
		joined.WriteString(u.text)
	}
	if joined.String() != text {
		t.Fatalf("units join to %q, want original text", joined.String())
	}

	trimmed := trimUnitsPrefix(units, 2)
	for i, u := range trimmed {
		if u.runeLen != runeLen(u.text) {
			t.Fatalf("trimmed unit[%d] %q runeLen = %d, want %d", i, u.text, u.runeLen, runeLen(u.text))
		}
	}
	trimmedText := unitsText(trimmed)
	if !strings.HasSuffix(text, trimmedText) {
		t.Fatalf("trimmed text %q is not a suffix of the source", trimmedText)
	}

	for i, c := range SplitText(text, SplitterConfig{
		ChunkSize: 24, ChunkOverlap: 8, Separators: []string{"\n\n", "\n", "。"},
	}) {
		if runeLen(c.Content) == 0 {
			t.Fatalf("chunk[%d] is empty", i)
		}
	}
}

func TestSplitOversizeUnitsCarryRuneLength(t *testing.T) {
	units := []splitUnit{
		{text: "短句", runeLen: 2, start: 0, end: 2},
		{text: "这是一段超过限制需要继续切分的中文文本", start: 2, end: 2 + runeLen("这是一段超过限制需要继续切分的中文文本")},
	}
	units[1].runeLen = runeLen(units[1].text)

	out := splitOversizeUnits(units, 6)
	var joined strings.Builder
	for i, u := range out {
		if u.runeLen != runeLen(u.text) {
			t.Fatalf("unit[%d] %q runeLen = %d, want %d", i, u.text, u.runeLen, runeLen(u.text))
		}
		if u.runeLen > 6 {
			t.Fatalf("unit[%d] %q has %d runes, over limit 6", i, u.text, u.runeLen)
		}
		joined.WriteString(u.text)
	}
	if joined.String() != units[0].text+units[1].text {
		t.Fatalf("split pieces join to %q", joined.String())
	}
}

func benchmarkPlainProseDoc() string {
	line := "乳腺磁共振成像用于评估分子分型，本文对队列进行了系统分析。\n"
	return strings.Repeat(line, (4<<20)/len(line))
}

func BenchmarkSplitTextPlainProse4MB(b *testing.B) {
	doc := benchmarkPlainProseDoc()
	cfg := DefaultConfig()
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if len(SplitText(doc, cfg)) == 0 {
			b.Fatal("missing chunks")
		}
	}
}
