package core

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMarkdownDocxInlineJSONAndDynamicFence(t *testing.T) {
	// Feishu Blocks wire schema, sanitized synthetic values. This is not a
	// claim that the fixture was captured from the live tenant.
	payload, err := os.ReadFile("testdata/docx-inline.json")
	require.NoError(t, err)
	var blocks []DocxBlock
	require.NoError(t, json.Unmarshal(payload, &blocks))
	md, _, err := blocksToMarkdown(context.Background(), nil, blocks)
	require.NoError(t, err)
	require.Contains(t, string(md), "Hello @同事参考文档$E=mc^2$")
	require.Contains(t, string(md), "`````\n  ```\nexample\n````\nend\n`````")
	require.NotContains(t, string(md), "private-token")
	require.Equal(t, 1, strings.Count(string(md), "参考文档"))
}

func TestMarkdownDocxActualRedactedBlocksJSON(t *testing.T) {
	payload, err := os.ReadFile("testdata/docx-live-redacted.json")
	require.NoError(t, err)
	var fixture struct {
		Pages []struct {
			HTTP int `json:"http"`
			Code int `json:"code"`
			Data struct {
				Items []DocxBlock `json:"items"`
			} `json:"data"`
		} `json:"pages"`
	}
	require.NoError(t, json.Unmarshal(payload, &fixture))
	require.Len(t, fixture.Pages, 1)
	page := fixture.Pages[0]
	require.Equal(t, 200, page.HTTP)
	require.Zero(t, page.Code)
	require.Len(t, page.Data.Items, 20)
	for _, block := range page.Data.Items {
		require.True(t, strings.HasPrefix(block.BlockID, "block-"))
	}
	md, _, err := blocksToMarkdown(context.Background(), nil, page.Data.Items)
	require.NoError(t, err)
	require.Contains(t, string(md), "[redacted]")
}
