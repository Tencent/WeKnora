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

func TestDingTalkMentionPreservesFormattedParagraphs(t *testing.T) {
	bold := rawJSON(`{"id":"a","blockType":"paragraph","children":[{"elementType":"text","text":"Owner","bold":true}]}`)
	link := rawJSON(`{"id":"b","blockType":"paragraph","children":[{"elementType":"link",
		"properties":{"href":"https://example.com"},"children":[{"elementType":"text","text":"Contact"}]}]}`)
	blocks := []json.RawMessage{
		bold, link,
		rawJSON(`{"id":"c","blockType":"paragraph","paragraph":{"text":"Ask "}}`),
		rawJSON(`{"id":"d","blockType":"table","table":{"cells":[["Owner"],[""]]}}`),
	}
	data := mentionResponse(t,
		`["p",{},["strong",{},"Owner"],`+testMention+`]`,
		`["p",{},["a",{"href":"https://example.com"},"Contact"],`+testMention+`]`,
		`["p",{},"Ask ",`+testMention+`]`,
		`["table",{},["tr",{},["tc",{},"Owner"]],["tr",{},["tc",{},`+testMention+`]]]`)
	require.NoError(t, mergeMentions(blocks, data))
	require.Equal(t, bold, blocks[0])
	require.Equal(t, link, blocks[1])
	got := renderDocument("", blocks).Markdown
	require.Contains(t, got, "**Owner**")
	require.Contains(t, got, "[Contact](https://example.com)")
	require.Contains(t, got, "Ask @Alex")
	require.Contains(t, got, "| @Alex |")
	require.NotContains(t, got, "private-id")
}

func TestDingTalkMentionPreservesNonTextInlineParagraphs(t *testing.T) {
	sticker := rawJSON(`{"id":"a","blockType":"paragraph","children":[
		{"elementType":"text","text":"Contact "},{"elementType":"sticker","properties":{"code":"[smile]"}}]}`)
	image := rawJSON(`{"id":"b","blockType":"paragraph","children":[
		{"elementType":"text","text":"Image "},
		{"elementType":"image","properties":{"src":"https://example.com/fixture.png"}}]}`)
	slot := rawJSON(`{"id":"c","blockType":"paragraph","children":[
		{"elementType":"text","text":"Slot "},
		{"elementType":"slot","children":[{"elementType":"text","text":"label"}]}]}`)
	// A slot may also render exactly like its top-level text; it still must not be flattened.
	textSlot := rawJSON(`{"id":"d","blockType":"paragraph","children":[{"elementType":"slot","text":"Opaque "}]}`)
	blocks := []json.RawMessage{
		sticker, image, slot, textSlot,
		rawJSON(`{"id":"e","blockType":"paragraph","paragraph":{"text":"Ask "}}`),
		rawJSON(`{"id":"f","blockType":"table","table":{"cells":[["Owner"],[""]]}}`),
	}
	data := mentionResponse(t,
		`["p",{},"Contact ",["sticker",{"code":"[smile]"}],`+testMention+`]`,
		`["p",{},"Image ",["img",{"src":"https://example.com/fixture.png"}],`+testMention+`]`,
		`["p",{},"Slot ",["slot",{},"label"],`+testMention+`]`,
		`["p",{},"Opaque ",`+testMention+`]`,
		`["p",{},"Ask ",`+testMention+`]`,
		`["table",{},["tr",{},["tc",{},"Owner"]],["tr",{},["tc",{},`+testMention+`]]]`)
	require.NoError(t, mergeMentions(blocks, data))
	require.Equal(t, []json.RawMessage{sticker, image, slot, textSlot}, blocks[:4])
	got := renderDocument("", blocks).Markdown
	require.Contains(t, got, `\[smile\]`)
	require.Contains(t, got, "![image](https://example.com/fixture.png)")
	require.Contains(t, got, "Slot label")
	require.Contains(t, got, "Ask @Alex")
	require.Contains(t, got, "| @Alex |")
	require.NotContains(t, got, "private-id")
}

func TestDingTalkMentionOpaqueParagraphStillChecksStructure(t *testing.T) {
	opaque := rawJSON(`{"id":"a","blockType":"paragraph","children":[
		{"elementType":"sticker","properties":{"code":"[smile]"}}]}`)
	for _, tc := range []struct {
		name  string
		block json.RawMessage
		data  []byte
	}{
		{"malformed JSONML", opaque, mentionResponse(t, `["p",{},{"data-type":"mention"}]`)},
		{"invalid mention", opaque, mentionResponse(t, `["p",{},["span",{"data-type":"mention","name":"Bad\nName"}]]`)},
		{"wrong ID", opaque, []byte(`{"success":true,"totalCount":1,"blocks":[{"blockId":"b","jsonml":"mention"}]}`)},
		{"incomplete page", opaque, []byte(`{"success":true,"hasMore":true,"totalCount":1,
			"blocks":[{"blockId":"a","jsonml":"mention"}]}`)},
		{
			"malformed nested Blocks child",
			rawJSON(`{"id":"a","blockType":"paragraph","children":[{"elementType":"slot","children":[7]}]}`),
			mentionResponse(t, `["p",{},`+testMention+`]`),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorIs(t, mergeMentions([]json.RawMessage{tc.block}, tc.data), errAlignment)
		})
	}
}

func TestDingTalkMentionFormattedParagraphStillChecksAlignment(t *testing.T) {
	for _, tree := range []string{
		`["p",{},"Changed",` + testMention + `]`,
		`["p",{},"Owner",["span",{"data-type":"mention","name":"Bad\nName"}]]`,
		`["p",{},"Owner",{"type":"mention"}]`,
	} {
		blocks := []json.RawMessage{rawJSON(`{"id":"a","blockType":"paragraph",
			"children":[{"elementType":"text","text":"Owner","bold":true}]}`)}
		require.ErrorIs(t, mergeMentions(blocks, mentionResponse(t, tree)), errAlignment)
	}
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

	// A new revision may contain both formatted and plain mentions. A true
	// alignment failure must keep r1 retryable; formatting alone must not.
	api.nodes["root"][0].ModifiedTime = "r2"
	api.blocks["doc"] = []json.RawMessage{
		rawJSON(`{"id":"a","blockType":"paragraph","children":[{"elementType":"text","text":"Owner","bold":true}]}`),
		rawJSON(`{"id":"b","blockType":"paragraph","paragraph":{"text":"Updated "}}`),
		rawJSON(`{"id":"c","blockType":"table","table":{"cells":[["Owner"],[""]]}}`),
	}
	formatted := `["p",{},["strong",{},"Owner"],` + testMention + `]`
	table := `["table",{},["tr",{},["tc",{},"Owner"]],["tr",{},["tc",{},` + testMention + `]]]`
	writeResponse := func(output []byte) {
		t.Helper()
		script := "#!/bin/sh\nprintf '%s' '" + string(output) + "'\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "dws"), []byte(script), 0o700))
	}
	writeResponse(mentionResponse(t, formatted, `["p",{},"Stale ",`+testMention+`]`, table))
	_, failed, err := connector.FetchIncremental(ctx, config, next)
	require.ErrorAs(t, err, &partial)
	decoded, err = decodeCursor(failed)
	require.NoError(t, err)
	require.Equal(t, "r1:mentions-v1", decoded.Resources["space"]["doc"])
	writeResponse(mentionResponse(t, formatted, `["p",{},"Updated ",`+testMention+`]`, table))
	items, next, err = connector.FetchIncremental(ctx, config, failed)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Contains(t, string(items[0].Content), "**Owner**")
	require.Contains(t, string(items[0].Content), "Updated @Alex")
	require.Contains(t, string(items[0].Content), "| @Alex |")
	decoded, err = decodeCursor(next)
	require.NoError(t, err)
	require.Equal(t, "r2:mentions-v1", decoded.Resources["space"]["doc"])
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
