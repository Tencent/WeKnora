package sourceloc

import (
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// TextBlocksForParsed accepts only a verbatim original or newline normalization.
// Parser ranges address parsed; locator ranges address the original after its
// UTF-8 BOM, as decoded by the viewer. Other edits must not acquire exact offsets.
func TextBlocksForParsed(original, parsed string) []types.SourceBlock {
	if !utf8.ValidString(original) || !utf8.ValidString(parsed) {
		return nil
	}
	body, bom := strings.CutPrefix(original, "\ufeff")
	parsedBody := parsed
	bias := 0
	if bom {
		if withoutBOM, kept := strings.CutPrefix(parsed, "\ufeff"); kept {
			parsedBody = withoutBOM
			bias = 1
		}
	}
	canonical := strings.ReplaceAll(strings.ReplaceAll(body, "\r\n", "\n"), "\r", "\n")
	if parsedBody != body && parsedBody != canonical {
		return nil
	}
	blocks := TextBlocks(parsedBody)
	// Exact input retains its original newline widths. Only the normalized
	// branch translates LF boundaries back across CRLF pairs.
	if parsedBody != body {
		runes := []rune(body)
		source, target := 0, 0
		originalOffset := func(boundary int) int {
			for target < boundary {
				if runes[source] == '\r' && source+1 < len(runes) && runes[source+1] == '\n' {
					source++
				}
				source++
				target++
			}
			return source
		}
		for i := range blocks {
			blocks[i].Locator.Start = originalOffset(blocks[i].Start)
			blocks[i].Locator.End = originalOffset(blocks[i].End)
		}
	}
	for i := range blocks {
		blocks[i].Start += bias
		blocks[i].End += bias
	}
	return blocks
}

// TextBlocks splits a plain-text original (Markdown, TXT) that the parser
// passed through unchanged into paragraph blocks whose text locators point at
// the same rune ranges of the original file.
func TextBlocks(content string) []types.SourceBlock {
	var blocks []types.SourceBlock
	start := -1 // rune offset where the current paragraph starts
	pos := 0
	blankRun := 0
	emit := func(end int) {
		if start >= 0 && end > start {
			blocks = append(blocks, types.SourceBlock{
				Start: start, End: end,
				Locator: types.SourceLocator{
					Type: types.SourceLocatorText, Mapping: "exact", Start: start, End: end,
				},
			})
		}
		start = -1
	}
	lineHasText := false
	lineStart := 0
	for _, r := range content {
		switch r {
		case '\n':
			if !lineHasText {
				blankRun++
				if blankRun == 1 {
					emit(lineStart)
				}
			} else {
				blankRun = 0
			}
			lineHasText = false
			lineStart = pos + 1
		case ' ', '\t', '\r':
		default:
			if !lineHasText && start < 0 {
				start = lineStart
			}
			lineHasText = true
		}
		pos++
	}
	emit(pos)
	return blocks
}
