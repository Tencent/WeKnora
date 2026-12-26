package tools

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestTruncateToolOutput(t *testing.T) {
	t.Run("short output unchanged", func(t *testing.T) {
		input := "hello world"
		result := TruncateToolOutput(input, 1000)
		assert.Equal(t, input, result)
	})

	t.Run("exact limit unchanged", func(t *testing.T) {
		input := strings.Repeat("a", 16000)
		result := TruncateToolOutput(input, 16000)
		assert.Equal(t, input, result)
	})

	t.Run("zero maxChars returns unchanged", func(t *testing.T) {
		input := strings.Repeat("a", 100)
		result := TruncateToolOutput(input, 0)
		assert.Equal(t, input, result)
	})

	t.Run("negative maxChars returns unchanged", func(t *testing.T) {
		input := strings.Repeat("a", 100)
		result := TruncateToolOutput(input, -1)
		assert.Equal(t, input, result)
	})

	t.Run("large output truncated with marker", func(t *testing.T) {
		input := strings.Repeat("H", 10000) + strings.Repeat("T", 10000)
		result := TruncateToolOutput(input, 5000)

		runeCount := utf8.RuneCountInString(result)
		assert.LessOrEqual(t, runeCount, 5000+truncationMarkerReserve,
			"truncated output rune count should be within limits")
		assert.True(t, strings.HasPrefix(result, "HHHH"),
			"should preserve head content")
		assert.True(t, strings.HasSuffix(result, "TTTT"),
			"should preserve tail content")
		assert.Contains(t, result, "output truncated")
		assert.Contains(t, result, "20000 → 5000 chars")
	})

	t.Run("50k output truncated to default limit", func(t *testing.T) {
		input := strings.Repeat("x", 50000)
		result := TruncateToolOutput(input, DefaultMaxToolOutput)

		runeCount := utf8.RuneCountInString(result)
		assert.Less(t, runeCount, DefaultMaxToolOutput+truncationMarkerReserve)
		assert.Contains(t, result, "output truncated")
	})

	t.Run("head and tail are from correct positions", func(t *testing.T) {
		head := strings.Repeat("A", 5000)
		mid := strings.Repeat("B", 5000)
		tail := strings.Repeat("C", 5000)
		input := head + mid + tail
		result := TruncateToolOutput(input, 5000)

		assert.True(t, strings.HasPrefix(result, "AAAA"))
		assert.True(t, strings.HasSuffix(result, "CCCC"))
	})

	t.Run("Chinese text truncated by rune count not bytes", func(t *testing.T) {
		// Each Chinese character is 3 bytes in UTF-8 but 1 rune.
		// 10000 Chinese chars = 30000 bytes. With maxChars=5000 runes,
		// the result should have ~5000 runes, not be cut at 5000 bytes.
		head := strings.Repeat("你", 5000)
		tail := strings.Repeat("好", 5000)
		input := head + tail
		result := TruncateToolOutput(input, 5000)

		resultRunes := utf8.RuneCountInString(result)
		assert.LessOrEqual(t, resultRunes, 5000+truncationMarkerReserve,
			"should truncate by rune count, not byte count")
		assert.True(t, strings.HasPrefix(result, "你你你"),
			"should preserve Chinese head content")
		assert.True(t, strings.HasSuffix(result, "好好好"),
			"should preserve Chinese tail content")
		assert.Contains(t, result, "10000 → 5000 chars")
	})

	t.Run("mixed CJK and ASCII", func(t *testing.T) {
		// Mix of 1-byte and 3-byte chars
		input := strings.Repeat("a", 3000) + strings.Repeat("中", 3000) +
			strings.Repeat("b", 3000) + strings.Repeat("文", 3000)
		result := TruncateToolOutput(input, 5000)

		resultRunes := utf8.RuneCountInString(result)
		assert.LessOrEqual(t, resultRunes, 5000+truncationMarkerReserve)
		assert.True(t, strings.HasPrefix(result, "aaa"))
		assert.True(t, strings.HasSuffix(result, "文文文"))
	})

	t.Run("CJK within limit unchanged", func(t *testing.T) {
		input := strings.Repeat("测", 100)
		result := TruncateToolOutput(input, 200)
		assert.Equal(t, input, result)
	})

	t.Run("small budget keeps only whole prefix runes", func(t *testing.T) {
		assert.Equal(t, "中📚\uFFFD", TruncateToolOutput("中📚\xff文", 3))
		assert.Equal(t, "a\uFFFD", TruncateToolOutput("a\xffb", 2))
	})

	t.Run("first budget above marker reserve keeps only the last rune", func(t *testing.T) {
		input := strings.Repeat("x", 201) + "📚"
		want := "\n\n... [output truncated: 202 → 201 chars, showing first 0 + last 1] ...\n\n📚"
		assert.Equal(t, want, TruncateToolOutput(input, 201))
	})

	t.Run("each invalid byte in the retained text becomes one replacement rune", func(t *testing.T) {
		input := "首🙂A\xff\xfeB界" + strings.Repeat("x", 201) + "📚\x80尾"
		marker := "\n\n... [output truncated: 211 → 210 chars, showing first 7 + last 3] ...\n\n"
		assert.Equal(t, "首🙂A\uFFFD\uFFFDB界"+marker+"📚\uFFFD尾", TruncateToolOutput(input, 210))
	})
}

func BenchmarkTruncateToolOutput(b *testing.B) {
	for _, tc := range []struct{ name, input string }{
		{"within_limit", strings.Repeat("a", 4096)},
		{"ascii_64KiB", strings.Repeat("content=example\n", 4096)},
		{"ascii_1MiB", strings.Repeat("content=example\n", 65536)},
		{"mixed", strings.Repeat("知识库检索完成\ninfo: 测试📚\n", 24000)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				TruncateToolOutput(tc.input, DefaultMaxToolOutput)
			}
		})
	}
}

func TestMaxToolOutputForRun(t *testing.T) {
	cases := []struct {
		configured, window, want int
	}{
		{0, 0, DefaultMaxToolOutput},
		{0, 128_000, DefaultMaxToolOutput},
		{0, 200_000, DefaultMaxToolOutput}, // the default window keeps the tuned ceiling
		{0, 256_000, 30_720},               // 24,000 × 256 / 200
		{0, 1_000_000, 120_000},
		{50_000, 256_000, 50_000}, // an agent setting wins
		{8_000, 1_000_000, 8_000},
	}
	for _, tc := range cases {
		if got := MaxToolOutputForRun(tc.configured, tc.window); got != tc.want {
			t.Errorf("MaxToolOutputForRun(%d, %d) = %d, want %d", tc.configured, tc.window, got, tc.want)
		}
	}
}
