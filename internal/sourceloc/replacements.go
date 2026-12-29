package sourceloc

import (
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// TextReplacement describes one replacement over rune offsets in a source
// document. Start and End refer to the text before any replacement is applied.
type TextReplacement struct {
	Start       int
	End         int
	Replacement string
}

// RemapBlocksWithReplacements shifts source blocks through a verified set of
// text replacements. It only succeeds when the replacements reproduce newText
// exactly and every block boundary is outside a replaced span. Callers can use
// RemapBlocks when this stricter path declines the input.
func RemapBlocksWithReplacements(
	blocks []types.SourceBlock,
	oldText, newText string,
	replacements []TextReplacement,
) ([]types.SourceBlock, bool) {
	if len(replacements) == 0 || oldText == newText {
		return nil, false
	}

	oldRunes := []rune(oldText)
	var rebuilt strings.Builder
	rebuilt.Grow(len(oldText))
	cursor := 0
	for _, replacement := range replacements {
		if replacement.Start < cursor || replacement.Start < 0 ||
			replacement.End <= replacement.Start || replacement.End > len(oldRunes) {
			return nil, false
		}
		rebuilt.WriteString(string(oldRunes[cursor:replacement.Start]))
		rebuilt.WriteString(replacement.Replacement)
		cursor = replacement.End
	}
	rebuilt.WriteString(string(oldRunes[cursor:]))
	if rebuilt.String() != newText {
		return nil, false
	}

	type mappedReplacement struct {
		start int
		end   int
		delta int
	}
	mapped := make([]mappedReplacement, 0, len(replacements))
	for _, replacement := range replacements {
		mapped = append(mapped, mappedReplacement{
			start: replacement.Start,
			end:   replacement.End,
			delta: utf8.RuneCountInString(replacement.Replacement) -
				(replacement.End - replacement.Start),
		})
	}

	mapOffset := func(offset int) (int, bool) {
		if offset < 0 || offset > len(oldRunes) {
			return 0, false
		}
		delta := 0
		for _, replacement := range mapped {
			if offset < replacement.start {
				break
			}
			if offset == replacement.start {
				return offset + delta, true
			}
			if offset < replacement.end {
				return 0, false
			}
			delta += replacement.delta
		}
		return offset + delta, true
	}

	shifted := make([]types.SourceBlock, 0, len(blocks))
	for _, block := range blocks {
		if block.Start < 0 || block.End <= block.Start || block.End > len(oldRunes) {
			return nil, false
		}
		start, ok := mapOffset(block.Start)
		if !ok {
			return nil, false
		}
		end, ok := mapOffset(block.End)
		if !ok || end <= start {
			return nil, false
		}
		shifted = append(shifted, types.SourceBlock{
			Start:   start,
			End:     end,
			Locator: block.Locator,
		})
	}
	return shifted, true
}
