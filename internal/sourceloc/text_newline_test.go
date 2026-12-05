package sourceloc

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTextBlocksForParsedOriginalOffsets(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n", "\r"} {
		for _, prefix := range []string{"", "\ufeff"} {
			for _, keepBOM := range []bool{false, true} {
				body := strings.Join([]string{
					"# 标题😀", "", "ID 00123; rate 12.50%.", "technical_mark-01", "", "末段",
				}, ending)
				parsed := strings.ReplaceAll(body, ending, "\n")
				if keepBOM {
					parsed = prefix + parsed
				}
				blocks := TextBlocksForParsed(prefix+body, parsed)
				require.Len(t, blocks, 3)
				for _, block := range blocks {
					originalQuote := string([]rune(body)[block.Locator.Start:block.Locator.End])
					parsedQuote := string([]rune(parsed)[block.Start:block.End])
					canonical := strings.ReplaceAll(originalQuote, "\r\n", "\n")
					canonical = strings.ReplaceAll(canonical, "\r", "\n")
					require.Equal(t, parsedQuote, canonical)
					require.Equal(t, "exact", block.Locator.Mapping)
				}
			}
		}
	}
}

func TestTextBlocksForParsedRefusesContentEdits(t *testing.T) {
	original := "# Technical specification\r\n\r\n| ID | Rate |\r\n| --- | --- |\r\n" +
		"| 00123 | 12.50% |\r\n\r\n```text\r\ntechnical_mark-01\r\n```"
	canonical := strings.ReplaceAll(original, "\r\n", "\n")
	for _, pair := range [][2]string{
		{"00123", "123"},
		{"12.50%", "12.51%"},
		{"technical_mark-01", "technical-mark-01"},
		{"| ID | Rate |", "| Rate | ID |"},
		{"# Technical specification", "# Revised specification"},
	} {
		require.Empty(t, TextBlocksForParsed(original, strings.ReplaceAll(canonical, pair[0], pair[1])))
	}
	for _, invalid := range []string{"\xff", "\ufeff\xff"} {
		require.Empty(t, TextBlocksForParsed(invalid, invalid))
	}
	require.Empty(t, TextBlocksForParsed("", ""))
	require.Empty(t, TextBlocksForParsed("\r\n", "\n"))
}

func TestTextBlocksForParsedMixedNewlines(t *testing.T) {
	original := "# Specification😀\r\n\r\nID 00123\rrate 12.50%\n\r\nfinal technical_mark-01\r"
	parsed := "# Specification😀\n\nID 00123\nrate 12.50%\n\nfinal technical_mark-01\n"
	blocks := TextBlocksForParsed(original, parsed)
	require.Len(t, blocks, 3)
	for _, block := range blocks {
		got := string([]rune(original)[block.Locator.Start:block.Locator.End])
		want := string([]rune(parsed)[block.Start:block.End])
		require.Equal(t, want, strings.ReplaceAll(strings.ReplaceAll(got, "\r\n", "\n"), "\r", "\n"))
	}
}
