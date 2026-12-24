package service

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBuildFallbackMessages_PrependsSystemAndEndsWithUser guards the model
// fallback path: the LLM input must start with a system message (the fallback
// instruction) and end with the user's question, with history in between.
// Previously the fallback dropped the system role entirely, producing a
// [user, assistant, user] input with no system message.
func TestBuildFallbackMessages_PrependsSystemAndEndsWithUser(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "这个文件内容"
	cm.History = []*types.History{
		{Query: "上一个问题", Answer: "上一个回答"},
	}

	msgs := buildFallbackMessages(cm, "No content directly matched...\n\nUser question: 这个文件内容")

	require.GreaterOrEqual(t, len(msgs), 2)
	assert.Equal(t, "system", msgs[0].Role, "fallback input must start with a system message")
	assert.Contains(t, msgs[0].Content, "No content directly matched")

	// History is replayed between system and the trailing user turn.
	assert.Equal(t, "user", msgs[1].Role)
	assert.Equal(t, "上一个问题", msgs[1].Content)
	assert.Equal(t, "assistant", msgs[2].Role)
	assert.Equal(t, "上一个回答", msgs[2].Content)

	last := msgs[len(msgs)-1]
	assert.Equal(t, "user", last.Role, "generation must be prompted by a trailing user turn")
	assert.Equal(t, "这个文件内容", last.Content)
}

// TestBuildFallbackMessages_PrefersRewriteQuery verifies the trailing user turn
// uses the rewritten query when available.
func TestBuildFallbackMessages_PrefersRewriteQuery(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "它怎么样"
	cm.RewriteQuery = "混元大模型性能怎么样"

	msgs := buildFallbackMessages(cm, "fallback instruction")

	last := msgs[len(msgs)-1]
	assert.Equal(t, "user", last.Role)
	assert.Equal(t, "混元大模型性能怎么样", last.Content)
}

// TestBuildFallbackMessages_EmptyPromptSkipsSystem ensures we don't inject an
// empty system message when there is no fallback instruction to carry.
func TestBuildFallbackMessages_EmptyPromptSkipsSystem(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "hello"

	msgs := buildFallbackMessages(cm, "   ")

	require.Len(t, msgs, 1)
	assert.Equal(t, "user", msgs[0].Role)
	assert.Equal(t, "hello", msgs[0].Content)
}

// TestBuildFallbackMessages_AttachesImagesToUserTurn confirms images ride on the
// trailing user message only when the chat model supports vision.
func TestBuildFallbackMessages_AttachesImagesToUserTurn(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "看图"
	cm.Images = []string{"https://example.com/a.png"}

	cm.ChatModelSupportsVision = false
	noVision := buildFallbackMessages(cm, "fallback")
	assert.Empty(t, noVision[len(noVision)-1].Images)

	cm.ChatModelSupportsVision = true
	withVision := buildFallbackMessages(cm, "fallback")
	assert.Equal(t, cm.Images, withVision[len(withVision)-1].Images)
}

func TestPrepareFallbackMessagesKeepsHistoricalSourcesNonCitable(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "follow-up"
	cm.History = []*types.History{{
		Query: "previous",
		Answer: `Previous <kb doc="Legacy" chunk_id="legacy-chunk" kb_id="legacy-kb" /> ` +
			`<web url="https://example.com/previous" title="Previous source" />`,
	}}

	messages, refs := prepareFallbackMessages(cm, "legacy fallback prompt")
	require.Contains(t, messages[0].Content, "Source handling protocol")
	require.Equal(t, `Previous <ref id="chunk://1"/> <ref id="url://1"/>`, messages[2].Content)
	// Fallback has no current retrieval evidence. Historical handles are kept
	// for navigation but must not authorize citations in the new answer.
	raw := `Answer <ref id="chunk://1"/><ref id="url://1"/>`
	require.Equal(t, "Answer ", refs.DecodeOutputText(raw))
	decoder := refs.StreamDecoder()
	streamed := decoder.Feed(`Answer <ref id="c`) +
		decoder.Feed(`1"/><ref id="w`) + decoder.Feed(`1"/>`) + decoder.Flush()
	require.Equal(t, "Answer ", streamed)
}

func TestPrepareFallbackMessagesSuppressesCitationsWhenDisabled(t *testing.T) {
	disabled := false
	cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{CitationEnabled: &disabled}}
	cm.Query = "follow-up"
	cm.History = []*types.History{{
		Query:  "previous",
		Answer: `Previous <kb doc="Legacy" chunk_id="legacy-chunk" />`,
	}}

	messages, refs := prepareFallbackMessages(cm, "legacy fallback prompt")
	require.Contains(t, messages[0].Content, "Source citations are disabled")
	require.Equal(t, `Previous <ref id="chunk://1"/>`, messages[2].Content)
	require.Equal(t, "answer ", refs.DecodeOutputText(`answer <ref id="chunk://1"/>`))
}

// TestBuildFallbackMessages_CarriesRecalledMemory guards long-term memory on
// the fallback path: the turn already recalled memories (the memory_recalled
// event fired) before retrieval came up empty, so the model-fallback input
// must carry the same memory prompt the non-fallback completion would —
// otherwise long-term memory silently stops working exactly when retrieval
// finds nothing.
func TestBuildFallbackMessages_CarriesRecalledMemory(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "XYZ-193 是什么？"
	cm.MemoryPrompt = "\n\n## User's long-term memory\n- 用户的验证标记是 XYZ-193"

	msgs := buildFallbackMessages(cm, "No content directly matched...")

	require.GreaterOrEqual(t, len(msgs), 1)
	assert.Equal(t, "system", msgs[0].Role)
	assert.Contains(t, msgs[0].Content, "XYZ-193")
	assert.Contains(t, msgs[0].Content, "User's long-term memory")
	// The memory must ride at the END of the system prompt (after the source
	// data boundary), matching the non-fallback completion path.
	assert.True(t,
		strings.HasSuffix(msgs[0].Content, "用户的验证标记是 XYZ-193"),
		"memory must be appended after the boundary prompts")
}

// TestBuildFallbackMessages_EmptyMemoryLeavesSystemUntouched verifies a turn
// without recalled memories produces the same system prompt as before.
func TestBuildFallbackMessages_EmptyMemoryLeavesSystemUntouched(t *testing.T) {
	cm := &types.ChatManage{}
	cm.Query = "hello"

	msgs := buildFallbackMessages(cm, "fallback instruction")

	require.GreaterOrEqual(t, len(msgs), 1)
	assert.NotContains(t, msgs[0].Content, "XYZ-193",
		"nothing was recalled, so no memory content may appear")
	assert.NotContains(t, msgs[0].Content, "long-term memory",
		"no memory block may be appended when nothing was recalled")
}
