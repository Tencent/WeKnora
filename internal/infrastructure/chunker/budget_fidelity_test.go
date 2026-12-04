package chunker

import (
	"strings"
	"testing"
)

func TestEmbeddingBudgetIncludesExternalTitleAndHeading(t *testing.T) {
	text := "# Specification\n\n" + strings.Repeat("正文。", 400)
	cfg := SplitterConfig{
		ChunkSize: 10000, TokenLimit: 100, Languages: []string{LangChinese},
		Strategy: StrategyHeading, EmbeddingPrefix: "NTOS 2026-12-03 00123 12.50%\n",
	}
	chunks := Split(text, cfg)
	if violations := CheckEmbeddingBudget(chunks, cfg); len(violations) != 0 {
		t.Fatalf("complete input exceeds configured allowance: %+v", violations)
	}
	for _, c := range chunks {
		if c.ContextHeader == "" {
			t.Fatal("heading context lost")
		}
	}
	assertChunkSourceSpans(t, chunks, text)
	if restoreTextFromChunks(chunks) != text {
		t.Fatal("source changed")
	}
}

func TestEmbeddingBudgetLongTableFieldRetainsIdentityAndColumns(t *testing.T) {
	text := "| ID | Date | Rate | Details |\n| --- | --- | --- | --- |\n" +
		"| 00123 | 2026-12-03 | 12.50% | " + strings.Repeat("测试数据；", 100) + " |\n"
	cfg := SplitterConfig{ChunkSize: 10000, TokenLimit: 160, Languages: []string{LangChinese}}
	chunks := SplitText(text, cfg)
	if violations := CheckEmbeddingBudget(chunks, cfg); len(violations) != 0 {
		t.Fatalf("%+v", violations)
	}
	rowStart := strings.Index(text, "| 00123") // prefix is ASCII, so byte/rune offsets agree.
	pieces := 0
	for _, c := range chunks {
		if c.End <= rowStart {
			continue
		}
		pieces++
		for _, required := range []string{"identity=00123", "| ID | Date | Rate | Details |"} {
			if !strings.Contains(c.ContextHeader, required) {
				t.Fatalf("row context missing %q", required)
			}
		}
		if c.Start > rowStart+31 && !strings.Contains(c.ContextHeader, "field= Details ") {
			t.Fatalf("continuation lost its field name: %q", c.ContextHeader)
		}
	}
	if pieces < 2 {
		t.Fatal("long row was not split")
	}
	assertChunkSourceSpans(t, chunks, text)
	if got := restoreTextFromChunks(chunks); got != text {
		t.Fatal("date, zero padding, percentage or row content changed")
	}
}

func TestEmbeddingBudgetImpossibleContextIsRetainedAndReported(t *testing.T) {
	text := "# " + strings.Repeat("Specification", 100) + "\n正文 00123 12.50%"
	cfg := SplitterConfig{ChunkSize: 10000, TokenLimit: 20, Languages: []string{LangChinese}, Strategy: StrategyHeading}
	chunks := Split(text, cfg)
	if len(CheckEmbeddingBudget(chunks, cfg)) == 0 {
		t.Fatal("impossible context was silently dropped")
	}
	if restoreTextFromChunks(chunks) != text {
		t.Fatal("source lost on refusal")
	}
	for _, c := range chunks {
		if c.ContextHeader == "" {
			t.Fatal("required heading dropped")
		}
	}
}

func TestEmbeddingBudgetIndivisibleTechnicalIdentifierIsRetained(t *testing.T) {
	text := "NTOS_" + strings.Repeat("00123_2026-12-03_12.50%", 600)
	cfg := SplitterConfig{ChunkSize: 10000, TokenLimit: 10, Languages: []string{LangEnglish}}
	chunks := SplitText(text, cfg)
	if len(CheckEmbeddingBudget(chunks, cfg)) == 0 {
		t.Fatal("technical identifier was silently cut")
	}
	if len(chunks) != 1 || chunks[0].Content != text {
		t.Fatal("identifier was changed")
	}
}

func TestHeadingCoalescingDoesNotHideSyntheticTableHeaders(t *testing.T) {
	chunks := []Chunk{
		{Content: "raw", ContextHeader: "# Heading", Start: 0, End: 3},
		{Content: "header\nnext", ContextHeader: "# Heading", Start: 3, End: 7},
	}
	if got := coalesceTinyChunks(chunks, 1000); len(got) != 2 {
		t.Fatal("synthetic prefix became an interior source span")
	}
}
