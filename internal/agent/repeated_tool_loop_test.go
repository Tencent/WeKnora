package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// These tests cover the no-progress guard for rounds that only re-run tool
// calls with a name+arguments pair already executed earlier in the turn: a
// model cycling between read-only calls ("view current page", "list synced
// tools") succeeds every time, so neither the failed-call streak nor the
// repeated-content guard ever fires while the iteration budget burns down
// without an answer.

func successfulToolResponse(id, name, args string) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls: []types.LLMToolCall{{
			ID:   id,
			Type: "function",
			Function: types.FunctionCall{
				Name:      name,
				Arguments: args,
			},
		}},
		Done:         true,
		FinishReason: "tool_calls",
	}}}
}

func plainAnswerResponse(content string) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		Content:      content,
		Done:         true,
		FinishReason: "stop",
	}}}
}

// twoCallResponse produces one model response that carries two tool calls,
// which the engine executes within the same round.
func twoCallResponse(id1, name1, args1, id2, name2, args2 string) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls: []types.LLMToolCall{
			{ID: id1, Type: "function", Function: types.FunctionCall{Name: name1, Arguments: args1}},
			{ID: id2, Type: "function", Function: types.FunctionCall{Name: name2, Arguments: args2}},
		},
		Done:         true,
		FinishReason: "tool_calls",
	}}}
}

func newLoopTestEngine(t *testing.T, model *mockChat, opts ...testEngineOption) *AgentEngine {
	t.Helper()
	engine := newTestEngine(t, model, opts...)
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(newCountingTool("view_page"))
	engine.toolRegistry.RegisterTool(newCountingTool("list_tools"))
	engine.toolRegistry.RegisterTool(newCountingTool("query_tools"))
	return engine
}

func guidanceSentTo(model *mockChat, call int) bool {
	if call >= len(model.calls) {
		return false
	}
	for _, message := range model.calls[call] {
		if message.Role == "user" && strings.Contains(message.Content,
			"only repeated tool calls with the same name and arguments") {
			return true
		}
	}
	return false
}

// guidanceCountIn counts how many guidance messages the given call's history
// carries; sent history is cumulative, so a single nudge shows up once in
// every later call.
func guidanceCountIn(model *mockChat, call int) int {
	count := 0
	if call >= len(model.calls) {
		return count
	}
	for _, message := range model.calls[call] {
		if message.Role == "user" && strings.Contains(message.Content,
			"only repeated tool calls with the same name and arguments") {
			count++
		}
	}
	return count
}

func allCallsGuidanceFree(model *mockChat) bool {
	for i := range model.calls {
		if guidanceSentTo(model, i) {
			return false
		}
	}
	return true
}

// Alternating successful re-reads must trigger exactly one nudge, and the
// model answering after it completes the turn normally.
func TestExecuteLoopNudgesAfterConsecutiveRepeatedToolCalls(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		successfulToolResponse("c1", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c2", "list_tools", `{}`),
		successfulToolResponse("c3", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c4", "list_tools", `{}`),
		successfulToolResponse("c5", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c6", "list_tools", `{}`),
		plainAnswerResponse("Based on the evidence collected, the tools are enabled."),
	}}
	engine := newLoopTestEngine(t, model)

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Based on the evidence collected, the tools are enabled.", state.FinalAnswer)
	require.Len(t, model.calls, 7)
	// Rounds 1-5 stay below the streak threshold; the nudge lands on round 6
	// (the 4th consecutive re-read round) and is visible to the next call.
	require.False(t, guidanceSentTo(model, 5))
	require.True(t, guidanceSentTo(model, 6))
	require.False(t, allCallsGuidanceFree(model))
}

// A model that ignores the nudge and keeps re-reading must not burn the whole
// iteration budget: the loop stops early and the final answer is synthesized
// from the evidence collected so far.
func TestExecuteLoopStopsAfterRepeatedToolCallsSurviveTheNudge(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		successfulToolResponse("c1", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c2", "list_tools", `{}`),
		successfulToolResponse("c3", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c4", "list_tools", `{}`),
		successfulToolResponse("c5", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c6", "list_tools", `{}`),
		successfulToolResponse("c7", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c8", "list_tools", `{}`),
		successfulToolResponse("c9", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c10", "list_tools", `{}`),
		plainAnswerResponse("Synthesized from collected evidence: cannot confirm."),
	}}
	engine := newLoopTestEngine(t, model, withMaxIterations(30))

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Synthesized from collected evidence: cannot confirm.", state.FinalAnswer)
	// 10 tool rounds plus the synthesis call; a 30-round budget would have
	// meant 30 tool rounds plus synthesis without the guard.
	require.Len(t, model.calls, 11)
	require.Len(t, state.RoundSteps, 10)
	// The nudge fired once before the stop and stays in the history synthesis
	// sees; no second nudge was sent while the streak continued.
	require.True(t, guidanceSentTo(model, 6))
	require.Equal(t, 1, guidanceCountIn(model, 10))
}

// One round containing a first-time call breaks the streak, so alternating a
// re-read with genuine exploration never trips the guard.
func TestExecuteLoopFreshToolCallBreaksRepeatedToolStreak(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		successfulToolResponse("c1", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c2", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c3", "query_tools", `{"q":"status"}`),
		successfulToolResponse("c4", "view_page", `{"url":"chat"}`),
		successfulToolResponse("c5", "query_tools", `{"q":"logs"}`),
		plainAnswerResponse("Mixed exploration finished with an answer."),
	}}
	engine := newLoopTestEngine(t, model)

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Mixed exploration finished with an answer.", state.FinalAnswer)
	require.Len(t, model.calls, 6)
	require.True(t, allCallsGuidanceFree(model))
}

// The same tool with different arguments is a first-time call every time:
// paginating or re-querying with new parameters must not be treated as a
// re-read.
func TestExecuteLoopDistinctArgumentsNeverCountAsRepeatedCalls(t *testing.T) {
	model := &mockChat{responses: []mockResponse{
		successfulToolResponse("c1", "view_page", `{"page":1}`),
		successfulToolResponse("c2", "view_page", `{"page":2}`),
		successfulToolResponse("c3", "view_page", `{"page":3}`),
		plainAnswerResponse("Paginated through everything and answered."),
	}}
	engine := newLoopTestEngine(t, model)

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Paginated through everything and answered.", state.FinalAnswer)
	require.Len(t, model.calls, 4)
	require.True(t, allCallsGuidanceFree(model))
}

// REGRESSION: a round pairing a re-read with a first-time call is a mixed
// round, not an all-repeat round. The verify-after-action shape — re-reading
// the same page each round while querying the catalog with fresh parameters —
// must never trip the guard, no matter how many such rounds run in a row. The
// streak bug this pins down counted any round containing a repeat, which
// nudged genuine exploration on its 5th mixed round and force-stopped it on
// the 8th.
func TestExecuteLoopMixedRoundsWithFreshCallsNeverTripTheGuard(t *testing.T) {
	responses := make([]mockResponse, 0, 10)
	// Round 1: both calls are first-time; every later round re-reads the same
	// page while querying the catalog with a fresh parameter.
	responses = append(responses,
		twoCallResponse("c1", "view_page", `{"url":"chat"}`, "q1", "query_tools", `{"q":"round-1"}`))
	for i := 2; i <= 9; i++ {
		responses = append(responses, twoCallResponse(
			fmt.Sprintf("c%d", i), "view_page", `{"url":"chat"}`,
			fmt.Sprintf("q%d", i), "query_tools", fmt.Sprintf(`{"q":"round-%d"}`, i)))
	}
	responses = append(responses, plainAnswerResponse("Mixed exploration answered normally after nine rounds."))
	model := &mockChat{responses: responses}
	engine := newLoopTestEngine(t, model, withMaxIterations(30))

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Mixed exploration answered normally after nine rounds.", state.FinalAnswer)
	// Nine mixed tool rounds plus the answer call: the loop ran past the
	// forced-stop threshold (8 all-repeat rounds) untouched.
	require.Len(t, model.calls, 10)
	require.Len(t, state.RoundSteps, 10)
	require.True(t, allCallsGuidanceFree(model))
}

// Rounds that repeat the same PAIR of calls are all-repeat rounds: two
// repeats in one round still count as one streak round, so the guard keeps
// nudging and force-stopping them exactly as it does single-call re-reads.
func TestExecuteLoopRepeatedCallPairsStillTripTheGuard(t *testing.T) {
	responses := make([]mockResponse, 0, 10)
	// Round 1 registers both calls as first-time; rounds 2-9 repeat the
	// identical pair, so every one of those rounds is an all-repeat round.
	responses = append(responses,
		twoCallResponse("c1", "view_page", `{"url":"chat"}`, "c1b", "list_tools", `{}`))
	for i := 2; i <= 9; i++ {
		responses = append(responses, twoCallResponse(
			fmt.Sprintf("c%d", i), "view_page", `{"url":"chat"}`,
			fmt.Sprintf("c%db", i), "list_tools", `{}`))
	}
	responses = append(responses, plainAnswerResponse("Synthesized from collected evidence: cannot confirm."))
	model := &mockChat{responses: responses}
	engine := newLoopTestEngine(t, model, withMaxIterations(30))

	state, err := engine.executeLoop(context.Background(), &types.AgentState{}, "are the tools on?",
		emptyMessages(), emptyTools(), "session", "message")

	require.NoError(t, err)
	require.True(t, state.IsComplete)
	require.Equal(t, "Synthesized from collected evidence: cannot confirm.", state.FinalAnswer)
	// The streak hits the nudge threshold on round 5 (visible from round 6's
	// call on) and the stop threshold on round 9; synthesis answers from the
	// collected evidence.
	require.Len(t, model.calls, 10)
	require.Len(t, state.RoundSteps, 9)
	require.False(t, guidanceSentTo(model, 4))
	require.True(t, guidanceSentTo(model, 5))
	require.Equal(t, 1, guidanceCountIn(model, 9))
}

func TestRecordToolCallTracksExecutedSignatures(t *testing.T) {
	guards := &loopGuards{}
	call := func(name, args string) types.ToolCall {
		return types.ToolCall{
			Name: name,
			Args: map[string]interface{}{"url": "chat"},
			Result: &types.ToolResult{
				Output: args,
			},
		}
	}
	require.False(t, guards.recordToolCall(call("view_page", "first")), "first execution is not a repeat")
	require.True(t, guards.recordToolCall(call("view_page", "second")), "same name+args is a repeat")
	require.False(t, guards.recordToolCall(call("list_tools", "third")), "different tool name is fresh")
	require.True(t, guards.recordToolCall(call("view_page", "fourth")), "re-read after another call is still a repeat")

	nameless := types.ToolCall{Args: map[string]interface{}{"url": "chat"}}
	require.False(t, guards.recordToolCall(nameless))

	unmarshalable := types.ToolCall{Name: "odd", Args: map[string]interface{}{"ch": make(chan int)}}
	require.False(t, guards.recordToolCall(unmarshalable))

	// Keys marshal canonically, so map key order cannot fake a fresh call.
	reordered := types.ToolCall{Name: "view_page", Args: map[string]interface{}{"url": "chat", "page": 1}}
	reorderedAgain := types.ToolCall{Name: "view_page", Args: map[string]interface{}{"page": 1, "url": "chat"}}
	require.False(t, guards.recordToolCall(reordered))
	require.True(t, guards.recordToolCall(reorderedAgain))
}

func TestToolCallSignatureRejectsUnusableCalls(t *testing.T) {
	signature, ok := toolCallSignature(types.ToolCall{})
	require.False(t, ok)
	require.Empty(t, signature)

	args := map[string]interface{}{"url": "chat"}
	signature, ok = toolCallSignature(types.ToolCall{Name: "view_page", Args: args})
	require.True(t, ok)
	require.Contains(t, signature, "view_page")
	var decoded map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(strings.SplitN(signature, "\x00", 2)[1]), &decoded))
	require.Equal(t, "chat", decoded["url"])
}
