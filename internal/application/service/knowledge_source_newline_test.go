package service

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAttachStructureBlocksAfterLineEndingNormalization(t *testing.T) {
	for _, ending := range []string{"\r\n", "\r"} {
		t.Run(map[string]string{"\r\n": "CRLF", "\r": "CR"}[ending], func(t *testing.T) {
			original := strings.Join([]string{
				"# Technical specification", "", "ID 00123; rate 12.50%.",
			}, ending)
			parsed := strings.ReplaceAll(original, ending, "\n")
			result := &types.ReadResult{MarkdownContent: parsed}
			attachStructureBlocks(context.Background(), "md", []byte(original), result)
			require.Len(t, result.SourceBlocks, 2)
			block := result.SourceBlocks[1]
			require.Equal(t, types.SourceLocatorText, block.Locator.Type)
			require.Equal(t, "exact", block.Locator.Mapping)
			originalQuote := string([]rune(original)[block.Locator.Start:block.Locator.End])
			require.Equal(t, "ID 00123; rate 12.50%.", originalQuote)
			require.Equal(t, "ID 00123; rate 12.50%.", string([]rune(parsed)[block.Start:block.End]))
		})
	}
}

func TestAttachStructureBlocksRejectsChangedTextAfterNewlineNormalization(t *testing.T) {
	original := "# Specification\r\n\r\nID 00123; rate 12.50%."
	for _, changed := range []string{"ID 123; rate 12.50%.", "ID 00123; rate 12.51%."} {
		result := &types.ReadResult{MarkdownContent: "# Specification\n\n" + changed}
		attachStructureBlocks(context.Background(), "md", []byte(original), result)
		require.Empty(t, result.SourceBlocks)
	}
}
