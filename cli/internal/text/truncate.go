package text

import "github.com/mattn/go-runewidth"

const ellipsis = "…"

// Truncate cuts s to at most maxWidth display columns (CJK / emoji occupy
// 2 columns; ASCII 1), appending "…" if truncated. Display width, not rune count.
//
// Edge cases:
//
//	maxWidth <= 0   -> ""
//	s already fits  -> s returned unchanged
//	ellipsis is 1 column, so truncate budget = maxWidth - 1
func Truncate(maxWidth int, s string) string {
	if maxWidth <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxWidth {
		return s
	}
	if maxWidth == 1 {
		return ellipsis
	}
	// Reserve one column for the ellipsis ourselves. runewidth.Truncate
	// subtracts StringWidth(tail) from the budget, and U+2026 is an East
	// Asian ambiguous-width character: under a CJK locale (EastAsianWidth,
	// e.g. macOS/Linux LANG=zh_CN.UTF-8) it measures 2 columns and would
	// cost an extra column or drop a fitting glyph. Most terminals draw
	// "…" in one column; the legacy Windows console with a CJK code page
	// draws it in two, so there the result can exceed maxWidth by one
	// column, which is accepted.
	return runewidth.Truncate(s, maxWidth-1, "") + ellipsis
}
