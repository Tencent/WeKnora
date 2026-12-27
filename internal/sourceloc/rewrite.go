package sourceloc

import (
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/types"
)

// RemapBlocksWithEdits re-aims blocks recorded against oldText at newText
// using exact replacement edits instead of re-aligning the text. It succeeds
// only when the edits are ordered, non-overlapping, in range, and reproduce
// newText verbatim from oldText, and no block boundary falls strictly inside a
// replaced span. On success the original locator metadata is preserved and
// block boundaries are shifted by the accumulated rune-length delta.
func RemapBlocksWithEdits(
	blocks []types.SourceBlock,
	oldText, newText string,
	rewrites *types.MarkdownRewriteLog,
) ([]types.SourceBlock, bool) {
	if rewrites == nil || rewrites.Base != oldText {
		return nil, false
	}
	oldRunes := []rune(oldText)

	var b strings.Builder
	b.Grow(len(oldText))
	editCursor := 0
	for _, e := range rewrites.Edits {
		if e.Start < editCursor || e.End <= e.Start || e.End > len(oldRunes) {
			return nil, false
		}
		b.WriteString(string(oldRunes[editCursor:e.Start]))
		b.WriteString(e.Replacement)
		editCursor = e.End
	}
	b.WriteString(string(oldRunes[editCursor:]))
	if b.String() != newText {
		return nil, false
	}

	type ruledEdit struct {
		start, end int
		delta      int
	}
	rules := make([]ruledEdit, 0, len(rewrites.Edits))
	for _, e := range rewrites.Edits {
		rules = append(rules, ruledEdit{
			start: e.Start,
			end:   e.End,
			delta: utf8.RuneCountInString(e.Replacement) - (e.End - e.Start),
		})
	}
	mapOffset := func(pos int) (int, bool) {
		if pos < 0 || pos > len(oldRunes) {
			return 0, false
		}
		delta := 0
		for _, e := range rules {
			if pos < e.start {
				break
			}
			if pos == e.start {
				return pos + delta, true
			}
			if pos < e.end {
				return 0, false
			}
			delta += e.delta
		}
		return pos + delta, true
	}

	out := make([]types.SourceBlock, 0, len(blocks))
	for _, block := range blocks {
		if block.Start < 0 || block.End > len(oldRunes) || block.End <= block.Start {
			continue
		}
		start, ok := mapOffset(block.Start)
		if !ok {
			return nil, false
		}
		end, ok := mapOffset(block.End)
		if !ok {
			return nil, false
		}
		if end <= start {
			continue
		}
		out = append(out, types.SourceBlock{Start: start, End: end, Locator: block.Locator})
	}
	return out, true
}
