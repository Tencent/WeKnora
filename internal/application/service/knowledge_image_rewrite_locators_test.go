package service

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestBuildSourceIndexPreservesPagesAcrossImageDestinationRewrite(t *testing.T) {
	const path = "images/x.png"
	lines := []string{
		"![示意图](" + path + ")",
		"表2.1测量要求",
		"设备安装参数",
		"样本数量12",
		"2.1",
		"仪器说明",
	}
	pages := []int{1, 1, 1, 1, 2, 2}
	source := strings.Join(lines, "\n\n")
	var blocks []types.SourceBlock
	start := 0
	for i, line := range lines {
		end := start + utf8.RuneCountInString(line)
		blocks = append(blocks, types.SourceBlock{
			Start: start, End: end,
			Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: pages[i], Mapping: "exact"},
		})
		start = end + 2
	}
	result := &types.ReadResult{
		MarkdownContent: source,
		SourceBlocks:    blocks,
		ImageRefs: []types.ImageRef{{
			Filename: path, OriginalRef: path, ImageData: []byte("test"), MimeType: "image/png", IsOriginal: true,
		}},
	}
	final, images, err := docparser.NewImageResolver().ResolveAndStore(
		context.Background(), result, &fakeFileService{}, 1,
	)
	require.NoError(t, err)
	require.NotEqual(t, source, final)
	require.NotNil(t, result.MarkdownRewrites)
	require.Len(t, result.MarkdownRewrites.Edits, 1)

	idx := buildSourceIndex(source, blocks, final, images, result.MarkdownRewrites)
	require.NotNil(t, idx)
	start = 0
	for i, line := range strings.Split(final, "\n\n") {
		locs := idx.LocatorsAt(start)
		require.Len(t, locs, 1, "region %d", i+1)
		require.Equal(t, pages[i], locs[0].Page, "region %d", i+1)
		require.Equal(t, "exact", locs[0].Mapping, "region %d", i+1)
		start += utf8.RuneCountInString(line) + 2
	}
}
