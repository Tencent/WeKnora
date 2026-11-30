package service

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKnowledgeParseCacheFingerprint(t *testing.T) {
	overrides := map[string]string{"parser_endpoint": "https://a", "ocr": "true"}
	base := knowledgeParseCacheFingerprint("file-hash", "xlsx", "mineru", overrides)

	// Map iteration order must never change the fingerprint, otherwise the same
	// inputs would miss the cache on a random basis.
	reordered := knowledgeParseCacheFingerprint("file-hash", "xlsx", "mineru",
		map[string]string{"ocr": "true", "parser_endpoint": "https://a"})
	require.Equal(t, base, reordered)

	require.NotEqual(t, base,
		knowledgeParseCacheFingerprint("other-hash", "xlsx", "mineru", overrides))
	require.NotEqual(t, base,
		knowledgeParseCacheFingerprint("file-hash", "docx", "mineru", overrides))
	require.NotEqual(t, base,
		knowledgeParseCacheFingerprint("file-hash", "xlsx", "builtin", overrides))
	require.NotEqual(t, base,
		knowledgeParseCacheFingerprint("file-hash", "xlsx", "mineru",
			map[string]string{"parser_endpoint": "https://a", "ocr": "false"}))
	require.NotEqual(t, base,
		knowledgeParseCacheFingerprint("file-hash", "xlsx", "mineru", nil))
}

func TestKnowledgeParseCacheEligible(t *testing.T) {
	knowledge := &types.Knowledge{FileHash: "file-hash"}
	require.True(t, knowledgeParseCacheEligible(false, "xlsx", knowledge))
	require.False(t, knowledgeParseCacheEligible(true, "xlsx", knowledge), "URL imports have no file hash")
	require.False(t, knowledgeParseCacheEligible(false, "png", knowledge), "images use the VLM path")
	require.False(t, knowledgeParseCacheEligible(false, "mp3", knowledge), "audio needs ASR over raw bytes")
	require.False(t, knowledgeParseCacheEligible(false, "xlsx", &types.Knowledge{}), "no file hash")
	require.False(t, knowledgeParseCacheEligible(false, "xlsx", nil))
}

func TestKnowledgeParseCacheRoundTrip(t *testing.T) {
	result := &types.ReadResult{
		MarkdownContent: "# 标题\n\n表格内容",
		ImageRefs: []types.ImageRef{{
			Filename:    "chart.png",
			OriginalRef: "chart.png",
			MimeType:    "image/png",
			ImageData:   []byte{0x89, 0x50, 0x4e, 0x47},
		}},
		Metadata: map[string]string{"pages": "3"},
		SourceBlocks: []types.SourceBlock{{
			Start:   0,
			End:     4,
			Locator: types.SourceLocator{Type: "spreadsheet", Sheet: "Sheet1", RowStart: 1, RowEnd: 2},
		}},
	}

	data, err := encodeKnowledgeParseCache(result)
	require.NoError(t, err)

	gz, err := gzip.NewReader(bytes.NewReader(data))
	require.NoError(t, err)
	defer gz.Close()

	var payload knowledgeParseCachePayload
	require.NoError(t, json.NewDecoder(gz).Decode(&payload))
	require.Equal(t, knowledgeParseCacheVersion, payload.Version)
	require.NotNil(t, payload.Result)
	require.Equal(t, result.MarkdownContent, payload.Result.MarkdownContent)
	require.Equal(t, "3", payload.Result.Metadata["pages"])
	require.Len(t, payload.Result.ImageRefs, 1)
	require.Equal(t, result.ImageRefs[0].ImageData, payload.Result.ImageRefs[0].ImageData)
	require.Len(t, payload.Result.SourceBlocks, 1)
	require.Equal(t, "Sheet1", payload.Result.SourceBlocks[0].Locator.Sheet)
}
