package dingtalk

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
)

const testMention = `["span",{"data-type":"mention","name":"@Alex","login":"private-id"},"@Alex"]`

func mentionResponse(t *testing.T, trees ...string) []byte {
	t.Helper()
	var blocks []map[string]string
	for i, tree := range trees {
		blocks = append(blocks, map[string]string{"blockId": string(rune('a' + i)), "jsonml": tree})
	}
	response, err := json.Marshal(map[string]any{"success": true, "totalCount": len(blocks), "blocks": blocks})
	require.NoError(t, err)
	return response
}

func TestDingTalkMentionMarkdown(t *testing.T) {
	blocks := []json.RawMessage{
		rawJSON(`{"id":"a","blockType":"paragraph","children":[{"elementType":"text","text":"Ask "}]}`),
		rawJSON(`{"id":"b","blockType":"table","table":{"cells":
          [["Service","Owner"],["Support"," / "],["Mail","@Alex"]]}}`),
	}
	data := mentionResponse(t,
		`["p",{},"Ask ",`+testMention+`]`,
		`["table",{},["tr",{},["tc",{},"Service"],["tc",{},"Owner"]],`+
			`["tr",{},["tc",{},"Support"],["tc",{},["p",{},`+testMention+`," / ",`+
			`["span",{"data-type":"mention","name":"A|B","login":"private-id"}]]]],`+
			`["tr",{},["tc",{},"Mail"],["tc",{},`+testMention+`]]]`)
	require.NoError(t, mergeMentions(blocks, data))
	got := renderDocument("", blocks).Markdown
	require.Contains(t, got, "Ask @Alex")
	require.Contains(t, got, `| Support | @Alex / @A\|B |`)
	require.Contains(t, got, "| Mail | @Alex |")
	require.NotContains(t, got, "private-id")
	require.NotContains(t, got, "@@")
}

func TestDingTalkMentionAlignment(t *testing.T) {
	blocks := []json.RawMessage{rawJSON(`{"id":"a","blockType":"paragraph","paragraph":{"text":"Ask "}}`)}
	for _, data := range [][]byte{
		[]byte(`{"success":true,"totalCount":1,"hasMore":true,"blocks":[{}]}`),
		[]byte(`{"success":true,"totalCount":2,"blocks":[{}]}`),
		[]byte(`{"success":true,"totalCount":1,"blocks":[{"blockId":"b","jsonml":"mention"}]}`),
		mentionResponse(t, `["p",{},"Previously ",`+testMention+`]`),
		mentionResponse(t, `["p",{},"Ask ",["span",{"data-type":"mention","name":"Bad\nName"}]]`),
	} {
		require.ErrorIs(t, mergeMentions(blocks, data), errAlignment)
	}
}

func TestDingTalkMentionRejectsChangedTable(t *testing.T) {
	blocks := []json.RawMessage{rawJSON(`{"id":"a","blockType":"table","table":{"cells":[["Sales",""]]}}`)}
	data := mentionResponse(t, `["table",{},["tr",{},["tc",{},"Support"],["tc",{},`+testMention+`]]]`)
	require.ErrorIs(t, mergeMentions(blocks, data), errAlignment)
}

func TestDingTalkMentionsOptInAndRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("DINGTALK_MENTION_PROFILES", "")
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	api := &fakeAPI{
		workspaces: []workspace{{ID: "space", RootNodeID: "root"}},
		nodes: map[string][]node{"root": {{
			ID: "doc", Type: "FILE", Category: "ALIDOC", Extension: "adoc", ModifiedTime: "r1",
		}}},
		blocks: map[string][]json.RawMessage{"doc": {
			rawJSON(`{"id":"a","blockType":"paragraph","paragraph":{"text":"Ask "}}`),
		}},
	}
	connector := testConnector(api)
	config := testConfig("space")
	items, prev, err := connector.FetchIncremental(ctx, config, nil)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NotContains(t, string(items[0].Content), "@Alex")
	t.Setenv("DINGTALK_MENTION_PROFILES", `[{"tenant_id":7,"operator_id":"union-id","node_id":"doc","profile":"demo"}]`)
	other := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(8))
	for _, scope := range []context.Context{t.Context(), other} {
		profiles, err := mentionProfiles(scope, "union-id")
		require.NoError(t, err)
		require.Empty(t, profiles)
	}
	profiles, err := mentionProfiles(ctx, "other")
	require.NoError(t, err)
	require.Empty(t, profiles)
	_, next, err := connector.FetchIncremental(ctx, config, prev)
	var partial *datasource.PartialFetchError
	require.ErrorAs(t, err, &partial)
	decoded, err := decodeCursor(next)
	require.NoError(t, err)
	require.Equal(t, "r1", decoded.Resources["space"]["doc"])

	output := mentionResponse(t, `["p",{},"Ask ",`+testMention+`]`)
	script := `#!/bin/sh
[ "$*" = "--profile=demo doc block list --node=doc --content-format=jsonml --format=json" ] || exit 1
printf '%s' '` + string(output) + `'
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dws"), []byte(script), 0o700))
	items, next, err = connector.FetchIncremental(ctx, config, next)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Contains(t, string(items[0].Content), "Ask @Alex")
	metadata, err := json.Marshal(items[0].Metadata)
	require.NoError(t, err)
	require.NotContains(t, string(metadata), "private-id")
	items, _, err = connector.FetchIncremental(ctx, config, next)
	require.NoError(t, err)
	require.Empty(t, items)
	t.Setenv("DINGTALK_MENTION_PROFILES", "")
	api.blocks["doc"] = []json.RawMessage{rawJSON(`{"id":"a","blockType":"paragraph","paragraph":{"text":"Ask "}}`)}
	items, _, err = connector.FetchIncremental(ctx, config, next)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.NotContains(t, string(items[0].Content), "@Alex")
}
