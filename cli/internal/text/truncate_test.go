package text_test

import (
	"testing"

	"github.com/Tencent/WeKnora/cli/internal/text"
	"github.com/mattn/go-runewidth"
)

func TestTruncate(t *testing.T) {
	tests := []struct {
		name     string
		maxWidth int
		s        string
		want     string
	}{
		{"no truncate ASCII", 20, "hello", "hello"},
		{"truncate ASCII", 5, "hello world", "hell…"},
		{"no truncate CJK", 8, "中文测试", "中文测试"},
		{"truncate CJK", 5, "中文测试", "中文…"},
		{"joined emoji", 3, "👩‍💻abc", "👩‍💻…"},
		{"empty", 5, "", ""},
		{"single char fits", 1, "a", "a"},
		{"truncate to width 1", 1, "abc", "…"},
		{"maxWidth zero", 0, "x", ""},
	}
	for _, tt := range tests {
		got := text.Truncate(tt.maxWidth, tt.s)
		if got != tt.want {
			t.Errorf("Truncate(%d, %q) = %q, want %q", tt.maxWidth, tt.s, got, tt.want)
		}
	}
}

// In a CJK locale go-runewidth measures the ellipsis as 2 columns
// (East Asian ambiguous width, e.g. Windows console code page 936).
// Truncate still reserves exactly 1 column for it.
func TestTruncateCJKLocaleEllipsisWidth(t *testing.T) {
	old := runewidth.DefaultCondition.EastAsianWidth
	runewidth.DefaultCondition.EastAsianWidth = true
	defer func() { runewidth.DefaultCondition.EastAsianWidth = old }()

	if w := runewidth.StringWidth("…"); w != 2 {
		t.Fatalf("precondition: StringWidth(…) = %d, want 2 under EastAsianWidth", w)
	}
	cases := []struct {
		maxWidth int
		s, want  string
	}{
		{5, "hello world", "hell…"},
		{5, "中文测试", "中文…"},
		{3, "👩‍💻abc", "👩‍💻…"},
		{1, "abc", "…"},
	}
	for _, c := range cases {
		if got := text.Truncate(c.maxWidth, c.s); got != c.want {
			t.Errorf("Truncate(%d, %q) = %q, want %q", c.maxWidth, c.s, got, c.want)
		}
	}
}
