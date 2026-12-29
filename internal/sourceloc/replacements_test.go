package sourceloc

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestRemapBlocksWithReplacementsPreservesPages(t *testing.T) {
	oldText := "![示意图](images/x.png)\n\n表2.1测量要求\n\n设备安装参数\n\n样本数量12\n\n2.1\n\n仪器说明"
	newText := "![示意图](local://tenant/long-image-name.png)\n\n表2.1测量要求\n\n设备安装参数\n\n样本数量12\n\n2.1\n\n仪器说明"
	lines := []string{"![示意图](images/x.png)", "表2.1测量要求", "设备安装参数", "样本数量12", "2.1", "仪器说明"}
	pages := []int{1, 1, 1, 1, 2, 2}
	blocks := make([]types.SourceBlock, 0, len(lines))
	start := 0
	for i, line := range lines {
		end := start + len([]rune(line))
		blocks = append(blocks, types.SourceBlock{
			Start: start,
			End:   end,
			Locator: types.SourceLocator{
				Type: types.SourceLocatorPDF, Page: pages[i], Mapping: "exact",
			},
		})
		start = end + 2
	}
	oldStart := runeIndex(oldText, "images/x.png")
	replacements := []TextReplacement{{
		Start:       oldStart,
		End:         oldStart + len([]rune("images/x.png")),
		Replacement: "local://tenant/long-image-name.png",
	}}

	got, ok := RemapBlocksWithReplacements(blocks, oldText, newText, replacements)
	require.True(t, ok)
	require.Len(t, got, len(blocks))
	for i := range got {
		require.Equal(t, pages[i], got[i].Locator.Page)
	}
	index := NewIndex(newText, got)
	finalStart := 0
	for i, line := range []string{
		"![示意图](local://tenant/long-image-name.png)",
		"表2.1测量要求",
		"设备安装参数",
		"样本数量12",
		"2.1",
		"仪器说明",
	} {
		locators := index.LocatorsAt(finalStart)
		require.Len(t, locators, 1, "line %d", i+1)
		require.Equal(t, pages[i], locators[0].Page, "line %d", i+1)
		finalStart += len([]rune(line)) + 2
	}
}

func TestRemapBlocksWithReplacementsRejectsUnsafeInput(t *testing.T) {
	oldText := "abcdef"
	newText := "abLONGef"
	blocks := []types.SourceBlock{{
		Start: 0, End: 3,
		Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1},
	}}
	_, ok := RemapBlocksWithReplacements(blocks, oldText, newText, []TextReplacement{{
		Start: 2, End: 4, Replacement: "LONG",
	}})
	require.False(t, ok)

	_, ok = RemapBlocksWithReplacements(blocks, oldText, "different", []TextReplacement{{
		Start: 2, End: 4, Replacement: "LONG",
	}})
	require.False(t, ok)
}

func TestRemapBlocksWithReplacementsAccumulatesDeltas(t *testing.T) {
	oldText := "甲(a)乙(bbbb)丙"
	newText := "甲(long-a)乙(b)丙"
	blocks := []types.SourceBlock{
		{Start: 0, End: runeIndex(oldText, "乙"), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}},
		{Start: runeIndex(oldText, "乙"), End: runeIndex(oldText, "丙"), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2}},
		{Start: runeIndex(oldText, "丙"), End: len([]rune(oldText)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 3}},
	}
	got, ok := RemapBlocksWithReplacements(blocks, oldText, newText, []TextReplacement{
		{Start: 2, End: 3, Replacement: "long-a"},
		{Start: 6, End: 10, Replacement: "b"},
	})
	require.True(t, ok)
	require.Len(t, got, 3)
	require.Equal(t, runeIndex(newText, "乙"), got[1].Start)
	require.Equal(t, runeIndex(newText, "丙"), got[2].Start)
}
