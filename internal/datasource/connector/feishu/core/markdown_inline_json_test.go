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
