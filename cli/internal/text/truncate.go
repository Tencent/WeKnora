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
	// e.g. Windows console code page 936) it measures 2 columns, which
	// would cost an extra column or drop a fitting glyph.
	return runewidth.Truncate(s, maxWidth-1, "") + ellipsis
}
