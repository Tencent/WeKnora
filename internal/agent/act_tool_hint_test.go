package agent

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRetiredDatabaseQueryDoesNotKeepArguments(t *testing.T) {
	engine := newTestEngine(t, &mockChat{})
	engine.toolRegistry = agenttools.NewToolRegistry()
	call := types.LLMToolCall{
		ID:       "old-call",
		Function: types.FunctionCall{Name: "database_query", Arguments: `{"sql":"SELECT 1"}`},
	}
	got := engine.runToolCall(context.Background(), call, 0, 1, 1, "session", "assistant")
	require.Equal(t, call.ID, got.ID)
	require.Empty(t, got.Args)
	require.False(t, got.Result.Success)
	require.Contains(t, got.Result.Error, "no longer available")

	step := &types.AgentStep{}
	engine.executeToolCalls(context.Background(), &types.ChatResponse{
		FinishReason: "length", ToolCalls: []types.LLMToolCall{call},
	}, step, 0, "session", "assistant")
	require.Len(t, step.ToolCalls, 1)
	require.False(t, step.ToolCalls[0].Result.Success)
	require.Empty(t, step.ToolCalls[0].Args)
}

// The tool-call hint is rendered in the UI's tool-call chip. Truncating it by
// bytes splits multi-byte CJK arguments mid-rune and ships invalid UTF-8 in
// the EventAgentToolCall hint, so truncation must be rune-based — the same
// rule truncateForLangfuse already documents for Langfuse previews.
func TestFormatToolHintTruncatesByRunes(t *testing.T) {
	// 30 CJK runes (90 bytes): within the 40-rune budget, must survive intact.
	short := formatToolHint(agenttools.ToolSearchKnowledge,
		map[string]any{"query": strings.Repeat("数", 30)})
	require.True(t, utf8.ValidString(short), "hint must stay valid UTF-8, got %q", short)
	require.Equal(t, `检索知识库("`+strings.Repeat("数", 30)+`")`, short)

	// 60 CJK runes (180 bytes): truncated at the 40th rune, never mid-rune.
	long := formatToolHint(agenttools.ToolSearchKnowledge,
		map[string]any{"query": strings.Repeat("数", 60)})
	require.True(t, utf8.ValidString(long), "hint must stay valid UTF-8, got %q", long)
	require.Equal(t, `检索知识库("`+strings.Repeat("数", 40)+`…")`, long)

	// ASCII longer than the budget keeps its byte-oriented behavior.
	ascii := formatToolHint(agenttools.ToolSearchKnowledge,
		map[string]any{"query": strings.Repeat("a", 50)})
	require.Equal(t, `检索知识库("`+strings.Repeat("a", 40)+`…")`, ascii)
}
