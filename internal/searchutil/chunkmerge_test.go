package searchutil

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestAppendWithOverlap_ContiguousNoTrim(t *testing.T) {
	// 首尾相接（无重叠），且 next 含 HTML 实体使其字符数 > EndAt-StartAt。
	// 旧的按位置公式会多切掉开头，这里应当整段保留。
	acc := "## 第二节\n\n"
	next := "| 列A | 列B |\n| 值1 | 含实体&#34;引号&#34;的内容 |\n"
	got := AppendWithOverlap(acc, next, 0)
	want := acc + next
	if got != want {
		t.Fatalf("contiguous merge mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestAppendWithOverlap_PrependedTableHeaderSkipped(t *testing.T) {
	// 模拟 chunker 给拆分表格补写表头：next 开头多了一份表头（零宽，位置不可见），
	// 真正的重叠行在表头之后。按位置裁剪会错位，按文本匹配应正确去重。
	header := "| 列1 | 列2 | 列3 |\n|:---|:---|:---|\n"
	overlapRows := "| 第5行 | 内容5A | 内容5B |\n| 第6行 | 内容6A | 内容6B |\n"
	accTail := "| 第4行 | 内容4A | 内容4B |\n" + overlapRows
	acc := header + "| 第1行 | x | — |\n" + accTail

	newRows := "| 第7行 | 内容7A | 内容7B |\n| 第8行 | 内容8A | 内容8B |\n"
	next := header + overlapRows + newRows

	// 位置重叠量大约是两行的长度（这里给个近似值即可，仅用于窗口估算）。
	got := AppendWithOverlap(acc, next, len([]rune(overlapRows)))
	want := acc + newRows
	if got != want {
		t.Fatalf("prepended-header merge mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestAppendWithOverlap_PlainOverlap(t *testing.T) {
	acc := "abcdefghijklmnopqrstuvwxyz0123"
	// next 与 acc 末尾 "klmnopqrstuvwxyz0123" 重叠，再接新内容
	next := "klmnopqrstuvwxyz0123ABCDEFG"
	got := AppendWithOverlap(acc, next, 20)
	want := "abcdefghijklmnopqrstuvwxyz0123ABCDEFG"
	if got != want {
		t.Fatalf("plain overlap mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestAppendWithOverlap_NoOverlap(t *testing.T) {
	acc := "hello world"
	next := "completely different"
	got := AppendWithOverlap(acc, next, 0)
	want := acc + next
	if got != want {
		t.Fatalf("no overlap mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestAppendWithExactOverlap_TrimsKnownOverlap(t *testing.T) {
	overlap := "shared boundary text"
	got, ok := AppendWithExactOverlap("before "+overlap, overlap+" after", len([]rune(overlap)))
	if !ok {
		t.Fatal("exact overlap should be accepted")
	}
	want := "before " + overlap + " after"
	if got != want {
		t.Fatalf("exact overlap mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestAppendWithExactOverlap_ZeroOverlapConcatenatesRepeatedText(t *testing.T) {
	// 首尾相接的两段都由同一周期性文本组成（表格行 / 日志行）。重叠量为 0 时
	// 必须原样拼接，不能去搜索后缀匹配，否则会吃掉 next 开头的重复行。
	row := "| cell | cell |\n"
	acc := "前言\n" + row + row
	next := row + row + row + "结尾\n"
	got, ok := AppendWithExactOverlap(acc, next, 0)
	if !ok {
		t.Fatal("zero overlap should be accepted")
	}
	if got != acc+next {
		t.Fatalf("zero overlap must concatenate verbatim:\n got=%q\nwant=%q", got, acc+next)
	}
}

func TestAppendWithExactOverlap_RejectsMismatchedOverlap(t *testing.T) {
	// 长度不变式成立但文本已经不同（HTML 实体、补写表头等），必须拒绝，
	// 由调用方回退到按文本匹配。
	if _, ok := AppendWithExactOverlap("abcdefghijkl", "XYZdefghijkl", 6); ok {
		t.Fatal("mismatched overlap should be rejected")
	}
}

func TestAppendWithExactOverlap_RejectsOverlapLongerThanBodies(t *testing.T) {
	if _, ok := AppendWithExactOverlap("short", "shorter", 99); ok {
		t.Fatal("overlap exceeding body length should be rejected")
	}
	if _, ok := AppendWithExactOverlap("short", "shorter", -1); ok {
		t.Fatal("negative overlap should be rejected")
	}
}

func TestJoinChunkContentUsesCurrentTextInsteadOfSourceOffsets(t *testing.T) {
	first := "first edited body with no original overlap"
	second := "second independently edited body"
	got := JoinChunkContent(first, second, "\n\n")
	want := first + "\n\n" + second
	if got != want {
		t.Fatalf("edited join mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestJoinChunkContentRemovesRealBoundaryOverlap(t *testing.T) {
	overlap := "shared boundary text"
	got := JoinChunkContent("before "+overlap, overlap+" after", "\n\n")
	want := "before " + overlap + " after"
	if got != want {
		t.Fatalf("overlap join mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestJoinChunkContentCollapsesExactContainment(t *testing.T) {
	outer := "prefix complete current body suffix"
	if got := JoinChunkContent(outer, "complete current body", "\n\n"); got != outer {
		t.Fatalf("contained body should be collapsed: %q", got)
	}
}

func TestMergeTextChunks_OrdersFiltersAndStitches(t *testing.T) {
	header := "| a | b |\n|:--|:--|\n"
	chunks := []*types.Chunk{
		{
			Content: header + "| r1 | x |\n| r2 | y |\n", ChunkType: types.ChunkTypeText,
			StartAt: 0, EndAt: 20, ChunkIndex: 0,
		},
		{
			// 补写表头 + 与上一段 r2 重叠 + 新行 r3
			Content: header + "| r2 | y |\n| r3 | z |\n", ChunkType: types.ChunkTypeText,
			StartAt: 10, EndAt: 40, ChunkIndex: 1,
		},
	}
	got := MergeTextChunks(chunks, "\n")
	want := header + "| r1 | x |\n| r2 | y |\n" + "| r3 | z |\n"
	if got != want {
		t.Fatalf("MergeTextChunks mismatch:\n got=%q\nwant=%q", got, want)
	}
}

func TestMergeTextChunks_GapSeparator(t *testing.T) {
	chunks := []*types.Chunk{
		nil,
		{Content: "first", ChunkType: types.ChunkTypeText, StartAt: 0, EndAt: 5, ChunkIndex: 0},
		{Content: "second", ChunkType: types.ChunkTypeText, StartAt: 100, EndAt: 106, ChunkIndex: 1},
	}
	got := MergeTextChunks(chunks, "\n")
	want := "first\nsecond"
	if got != want {
		t.Fatalf("gap separator mismatch:\n got=%q\nwant=%q", got, want)
	}
}

// TestMergeTextChunks_RepeatedLinesKeepKnownOverlap covers text whose lines
// repeat (logs, lists, table rows). The suffix search finds a match far longer
// than the real overlap there, so the chunk coordinates must decide instead.
func TestMergeTextChunks_RepeatedLinesKeepKnownOverlap(t *testing.T) {
	chunksOf := func(src string, spans [][2]int) []*types.Chunk {
		runes := []rune(src)
		chunks := make([]*types.Chunk, 0, len(spans))
		for i, span := range spans {
			end := min(span[1], len(runes))
			chunks = append(chunks, &types.Chunk{
				Content: string(runes[span[0]:end]), ChunkType: types.ChunkTypeText,
				StartAt: span[0], EndAt: end, ChunkIndex: i,
			})
		}
		return chunks
	}

	var logLines strings.Builder
	for i := range 60 {
		if i%10 == 0 {
			fmt.Fprintf(&logLines, "2026-01-01 WARN slow request id=%d\n", i)
			continue
		}
		logLines.WriteString("2026-01-01 INFO request handled ok\n")
	}

	tests := []struct {
		name  string
		src   string
		spans [][2]int
	}{
		{
			name:  "repeated row in the overlap",
			src:   "alpha\n" + strings.Repeat("repeat line here\n", 4) + "omega\n",
			spans: [][2]int{{0, 40}, {23, 1 << 20}},
		},
		{
			name:  "log lines, 14-line chunks overlapping by 2 lines",
			src:   logLines.String(),
			spans: [][2]int{{0, 490}, {420, 910}, {840, 1330}, {1260, 1750}, {1680, 1 << 20}},
		},
		{
			name:  "repeated list items",
			src:   "清单：\n" + strings.Repeat("- 已核对，无异常。\n", 30) + "结束。\n",
			spans: [][2]int{{0, 150}, {110, 260}, {220, 1 << 20}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MergeTextChunks(chunksOf(tt.src, tt.spans), "\n")
			if got != tt.src {
				t.Fatalf("merged text differs from the source: got %d runes, want %d\n got=%q",
					len([]rune(got)), len([]rune(tt.src)), got)
			}
		})
	}
}

// TestAppendWithOverlap_ContiguousRealContentRepeat is a regression test:
// two chunks are strictly contiguous (positionOverlap==0), but a boilerplate
// sentence at the tail of acc reappears inside the head window of next as
// real content (the same sentence is written multiple times in the document).
// The old algorithm would enter text matching and, due to the headSlack
// floor of 320, mistake the head of next for a prepended table header and
// delete it, causing irreversible content loss. After the fix it should
// concatenate directly without trimming.
func TestAppendWithOverlap_ContiguousRealContentRepeat(t *testing.T) {
	repeat := "The system shall maintain a complete audit trail of all transactions."
	acc := "3.2 Logging Requirements\n\n" + repeat
	next := "\n\n5.1 Security Controls\n\n* Role-based access\n* Encryption at rest\n\n5.2 Compliance\n\n" + repeat + " This satisfies SOC 2."
	got := AppendWithOverlap(acc, next, 0)
	want := acc + next
	if got != want {
		t.Fatalf("contiguous real-content repeat must not trim:\n got.len=%d\nwant.len=%d\n got.tail=%q\nwant.tail=%q",
			len(got), len(want), got[len(acc)-50:], want[len(acc)-50:])
	}
}
