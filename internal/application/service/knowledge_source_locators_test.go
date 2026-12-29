package service

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/models/asr"
	"github.com/Tencent/WeKnora/internal/sourceloc"
	"github.com/Tencent/WeKnora/internal/types"
)

func TestAttachStructureBlocksForPassThroughText(t *testing.T) {
	content := "# 标题\n\n正文一段\n\n正文二段"
	result := &types.ReadResult{MarkdownContent: content}
	attachStructureBlocks(context.Background(), "md", []byte(content), result)
	require.Len(t, result.SourceBlocks, 3)
	assert.Equal(t, types.SourceLocatorText, result.SourceBlocks[1].Locator.Type)

	// A parser that rewrote the text gets no text locators.
	rewritten := &types.ReadResult{MarkdownContent: "different"}
	attachStructureBlocks(context.Background(), "txt", []byte(content), rewritten)
	assert.Empty(t, rewritten.SourceBlocks)

	// Blocks a parser already reported are kept.
	kept := &types.ReadResult{MarkdownContent: content, SourceBlocks: []types.SourceBlock{{Start: 0, End: 1}}}
	attachStructureBlocks(context.Background(), "md", []byte(content), kept)
	assert.Len(t, kept.SourceBlocks, 1)

	// Viewers decode without the BOM, so text offsets start after it while
	// the blocks still cover the markdown that holds it.
	withBOM := "\ufeff正文一段\n\n正文二段"
	bom := &types.ReadResult{MarkdownContent: withBOM}
	attachStructureBlocks(context.Background(), "txt", []byte(withBOM), bom)
	require.Len(t, bom.SourceBlocks, 2)
	assert.Equal(t, 1, bom.SourceBlocks[0].Start)
	assert.Equal(t, 0, bom.SourceBlocks[0].Locator.Start)
	assert.Equal(t, 6, bom.SourceBlocks[1].Locator.Start)
	assert.Equal(t, 7, bom.SourceBlocks[1].Start)
}

func TestTranscriptWithSegments(t *testing.T) {
	text, blocks := transcriptWithSegments(&asr.TranscriptionResult{
		Text: "你好世界。再见。",
		Segments: []asr.Segment{
			{Start: 0, End: 1.5, Text: " 你好世界。"},
			{Start: 1.5, End: 2.25, Text: "再见。"},
		},
	})
	assert.Equal(t, "你好世界。\n再见。", text)
	require.Len(t, blocks, 2)
	assert.Equal(t, 6, blocks[1].Start)
	assert.Equal(t, int64(1500), blocks[1].Locator.StartMs)
	assert.Equal(t, int64(2250), blocks[1].Locator.EndMs)

	text, blocks = transcriptWithSegments(&asr.TranscriptionResult{Text: "plain"})
	assert.Equal(t, "plain", text)
	assert.Nil(t, blocks)
}

func TestBuildSourceIndexFollowsRewritesAndPlacesImages(t *testing.T) {
	parsed := "第一页文字\r\n\r\n![p2](images/p2.jpg)"
	final := "第一页文字\n\n![p2](local://tenant/p2.jpg)"
	blocks := []types.SourceBlock{
		{Start: 0, End: 5, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}},
		{Start: 9, End: len([]rune(parsed)), Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 2}},
	}
	images := []docparser.StoredImage{{ServingURL: "local://tenant/p2.jpg"}}
	idx := buildSourceIndex(parsed, blocks, final, images)
	require.NotNil(t, idx)
	locs := idx.Locators(0, 5)
	require.Len(t, locs, 1)
	assert.Equal(t, "第一页文字", locs[0].Quote)
	require.Len(t, images[0].SourceLocators, 1)
	assert.Equal(t, 2, images[0].SourceLocators[0].Page)

	assert.Nil(t, buildSourceIndex("x", nil, "x", nil))
}

func TestBuildSourceIndexPreservesImageURLRewriteLocators(t *testing.T) {
	lines := []string{"![示意图](images/x.png)", "表2.1测量要求", "设备安装参数", "样本数量12", "2.1", "仪器说明"}
	pages := []int{1, 1, 1, 1, 2, 2}
	parsed := strings.Join(lines, "\n\n")
	final := strings.Replace(parsed, "images/x.png", "local://tenant/long-image-name.png", 1)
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
	images := []docparser.StoredImage{{
		OriginalRef: "images/x.png",
		ServingURL:  "local://tenant/long-image-name.png",
	}}

	index := buildSourceIndex(parsed, blocks, final, images)
	require.NotNil(t, index)
	finalStart := 0
	for i, line := range strings.Split(final, "\n\n") {
		locators := index.LocatorsAt(finalStart)
		require.Len(t, locators, 1, "line %d", i+1)
		require.Equal(t, pages[i], locators[0].Page, "line %d", i+1)
		finalStart += len([]rune(line)) + 2
	}
}

func TestImageURLReplacementsRequireVerbatimReconstruction(t *testing.T) {
	parsed := "![图](images/x.png)\n\n正文"
	images := []docparser.StoredImage{{
		OriginalRef: "images/x.png",
		ServingURL:  "local://tenant/x.png",
	}}
	replacements, ok := imageURLReplacements(parsed, images)
	require.True(t, ok)
	_, ok = sourceloc.RemapBlocksWithReplacements(
		[]types.SourceBlock{{Start: 0, End: 5, Locator: types.SourceLocator{Type: types.SourceLocatorPDF, Page: 1}}},
		parsed,
		"![图](local://tenant/x.png)\n\n正文被改写",
		replacements,
	)
	require.False(t, ok)
}

func TestResolveAndStoreThenBuildSourceIndexPreservesPages(t *testing.T) {
	var imageData bytes.Buffer
	require.NoError(t, png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 128, 128))))
	parsed := "![示意图](images/x.png)\n\n表2.1测量要求\n\n设备安装参数\n\n样本数量12\n\n2.1\n\n仪器说明"
	result := &types.ReadResult{
		MarkdownContent: parsed,
		ImageRefs: []types.ImageRef{{
			Filename:    "x.png",
			OriginalRef: "images/x.png",
			MimeType:    "image/png",
			ImageData:   imageData.Bytes(),
		}},
	}
	blocks := make([]types.SourceBlock, 0, 6)
	lines := strings.Split(parsed, "\n\n")
	pages := []int{1, 1, 1, 1, 2, 2}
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
	result.SourceBlocks = blocks

	final, images, err := docparser.NewImageResolver().ResolveAndStore(
		context.Background(), result, &fakeFileService{}, 1,
	)
	require.NoError(t, err)
	require.Len(t, images, 1)
	index := buildSourceIndex(parsed, blocks, final, images)
	require.NotNil(t, index)
	finalStart := 0
	for i, line := range strings.Split(final, "\n\n") {
		locators := index.LocatorsAt(finalStart)
		require.Len(t, locators, 1, "line %d", i+1)
		require.Equal(t, pages[i], locators[0].Page, "line %d", i+1)
		finalStart += len([]rune(line)) + 2
	}
}
