package sourceloc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestRemapBlocksWithEditsShiftsOffsetsAndPreservesLocators(t *testing.T) {
	oldText := "图见 ![图](a.png)\n\n第二段"
	newText := "图见 ![图](local://tenant/long-name.png)\n\n第二段"
	editStart := runeIndex(oldText, "a.png")
	editEnd := editStart + len([]rune("a.png"))
	blocks := []types.SourceBlock{
		{
			Start: 0,
			End:   runeIndex(oldText, "\n\n"),
			Locator: types.SourceLocator{
				Type: types.SourceLocatorPDF, Page: 1, Mapping: "exact",
				BBox: []float64{0.1, 0.2, 0.3, 0.4}, SourceID: "p1",
			},
		},
		{
			Start: runeIndex(oldText, "第二段"),
			End:   len([]rune(oldText)),
			Locator: types.SourceLocator{
				Type: types.SourceLocatorPDF, Page: 2, Mapping: "exact",
			},
		},
	}
	rewrites := &types.MarkdownRewriteLog{
		Base: oldText,
		Edits: []types.MarkdownEdit{{
			Start: editStart, End: editEnd, Replacement: "local://tenant/long-name.png",
		}},
	}
	got, ok := RemapBlocksWithEdits(blocks, oldText, newText, rewrites)
	require.True(t, ok)
	require.Len(t, got, 2)
	require.Equal(t, 0, got[0].Start)
	require.Equal(t, runeIndex(newText, "\n\n"), got[0].End)
	require.Equal(t, runeIndex(newText, "第二段"), got[1].Start)
	require.Equal(t, len([]rune(newText)), got[1].End)
	require.Equal(t, blocks[0].Locator, got[0].Locator)
	require.Equal(t, blocks[1].Locator, got[1].Locator)
	locs := NewIndex(newText, got).LocatorsAt(got[1].Start)
	require.Len(t, locs, 1)
	require.Equal(t, 2, locs[0].Page)
}

func TestRemapBlocksWithEditsAccumulatesMultipleDeltas(t *testing.T) {
	oldText := "甲(a)乙(bbbb)丙"
	newText := "甲(long-a)乙(b)丙"
	blocks := []types.SourceBlock{
		{Start: 0, End: runeIndex(oldText, "乙"), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}},
		{
			Start:   runeIndex(oldText, "乙"),
			End:     runeIndex(oldText, "丙"),
			Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2},
		},
		{
			Start:   runeIndex(oldText, "丙"),
			End:     len([]rune(oldText)),
			Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 3},
		},
	}
	rewrites := &types.MarkdownRewriteLog{
		Base: oldText,
		Edits: []types.MarkdownEdit{
			{Start: 2, End: 3, Replacement: "long-a"},
			{Start: 6, End: 10, Replacement: "b"},
		},
	}
	require.Equal(t, newText, "甲(long-a)乙(b)丙")
	got, ok := RemapBlocksWithEdits(blocks, oldText, newText, rewrites)
	require.True(t, ok)
	require.Len(t, got, 3)
	require.Equal(t, runeIndex(newText, "乙"), got[1].Start)
	require.Equal(t, runeIndex(newText, "乙"), got[0].End)
	require.Equal(t, runeIndex(newText, "丙"), got[2].Start)
	require.Equal(t, runeIndex(newText, "丙"), got[1].End)
	require.Equal(t, len([]rune(newText)), got[2].End)
}

func TestRemapBlocksWithEditsRejectsUnsafeRewrite(t *testing.T) {
	oldText := "abcdef"
	newText := "abXYef"
	block := []types.SourceBlock{{Start: 0, End: 3, Locator: types.SourceLocator{Type: "pdf", Page: 1}}}
	rewrites := &types.MarkdownRewriteLog{
		Base:  oldText,
		Edits: []types.MarkdownEdit{{Start: 2, End: 5, Replacement: "XY"}},
	}
	_, ok := RemapBlocksWithEdits(block, oldText, newText, rewrites)
	require.False(t, ok, "a block boundary inside the replaced span cannot be shifted")

	wrongText := &types.MarkdownRewriteLog{
		Base:  oldText,
		Edits: []types.MarkdownEdit{{Start: 1, End: 3, Replacement: "ZZ"}},
	}
	_, ok = RemapBlocksWithEdits(block, oldText, newText, wrongText)
	require.False(t, ok, "edits that do not reproduce the new text must fall back")

	wrongBase := &types.MarkdownRewriteLog{
		Base:  "not-the-old-text",
		Edits: []types.MarkdownEdit{{Start: 2, End: 5, Replacement: "XY"}},
	}
	_, ok = RemapBlocksWithEdits(block, oldText, newText, wrongBase)
	require.False(t, ok)

	overlap := &types.MarkdownRewriteLog{
		Base: oldText,
		Edits: []types.MarkdownEdit{
			{Start: 2, End: 4, Replacement: "X"},
			{Start: 3, End: 5, Replacement: "Y"},
		},
	}
	_, ok = RemapBlocksWithEdits(block, oldText, newText, overlap)
	require.False(t, ok)
}

func TestRemapBlocksWithEditsKeepsBoundariesAtSpanEdges(t *testing.T) {
	oldText := "abcde"
	newText := "LONGcde"
	rewrites := &types.MarkdownRewriteLog{
		Base:  oldText,
		Edits: []types.MarkdownEdit{{Start: 0, End: 2, Replacement: "LONG"}},
	}
	// Block starts at the edit start and ends at the edit end; both boundaries
	// are on the edge, not inside, so they can be shifted.
	blocks := []types.SourceBlock{{Start: 0, End: 2, Locator: types.SourceLocator{Type: "pdf", Page: 1}}}
	got, ok := RemapBlocksWithEdits(blocks, oldText, newText, rewrites)
	require.True(t, ok)
	require.Len(t, got, 1)
	require.Equal(t, 0, got[0].Start)
	require.Equal(t, 4, got[0].End)
}
