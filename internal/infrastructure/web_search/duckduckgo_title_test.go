package web_search

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestExtractTitlePreservesUnicodeBoundary(t *testing.T) {
	chinese := "\u6280\u672f\u89c4\u683c"
	cases := []struct {
		name string
		text string
		want string
	}{
		{name: "empty"},
		{name: "trim_first_line", text: "  title  \nsecond", want: "title"},
		{name: "ascii_limit", text: strings.Repeat("a", 100), want: strings.Repeat("a", 100)},
		{name: "ascii_overflow", text: strings.Repeat("a", 101), want: strings.Repeat("a", 100) + "..."},
		{name: "chinese_below_limit", text: strings.Repeat(chinese, 20), want: strings.Repeat(chinese, 20)},
		{name: "chinese_limit", text: strings.Repeat(chinese, 25), want: strings.Repeat(chinese, 25)},
		{
			name: "chinese_overflow",
			text: strings.Repeat(chinese, 26),
			want: strings.Repeat(chinese, 25) + "...",
		},
		{
			name: "supplementary_character_at_limit",
			text: strings.Repeat("a", 99) + "\U0001f680tail",
			want: strings.Repeat("a", 99) + "\U0001f680...",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractTitle(tc.text)
			require.True(t, utf8.ValidString(got), "citation title must remain valid UTF-8")
			require.Equal(t, tc.want, got)
		})
	}
}
