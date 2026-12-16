package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sequenceTool succeeds every time and returns outputs[i] on the i-th call,
// repeating the last one once the list runs out.
type sequenceTool struct {
	agenttools.BaseTool
	outputs []string
	calls   int
}

func newSequenceTool(name string, outputs ...string) *sequenceTool {
	return &sequenceTool{
		BaseTool: agenttools.NewBaseTool(name, "test", json.RawMessage(`{"type":"object"}`)),
		outputs:  outputs,
	}
}

func (t *sequenceTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	out := t.outputs[len(t.outputs)-1]
	if t.calls < len(t.outputs) {
		out = t.outputs[t.calls]
	}
	t.calls++
	return &types.ToolResult{Success: true, Output: out}, nil
}

func toolCallResponse(name, args string) mockResponse {
	return mockResponse{chunks: []types.StreamResponse{{
		ResponseType: types.ResponseTypeAnswer,
		ToolCalls: []types.LLMToolCall{{
			ID: "call", Type: "function",
			Function: types.FunctionCall{Name: name, Arguments: args},
		}},
		Done: true, FinishReason: "tool_calls",
	}}}
}

// The runtime notice reaches the model through ChatOptions, not the history.
func hasRepeatedToolNotice(opts *chat.ChatOptions) bool {
	return opts != nil && strings.Contains(opts.RuntimeNotice, `"type":"repeated_tool_calls"`)
}

type varyingDurationShell struct{ calls int }

func (s *varyingDurationShell) ExecShellCommand(
	context.Context, string, string, string, time.Duration, map[string]string,
) (*sandbox.ExecuteResult, error) {
	s.calls++
	return &sandbox.ExecuteResult{Duration: time.Duration(s.calls) * 11 * time.Millisecond}, nil
}

// The loop from the report: unlimited iterations, and the model keeps issuing
// the same shell command whose result is a successful empty match. The model
// is told after the notice threshold and the turn stops at the hard limit.
// mockChat fails the test if the loop asks for one round more than that.
func TestExecuteLoop_RepeatedSuccessfulToolCallsStopAtTheGuard(t *testing.T) {
	rounds := make([]mockResponse, maxRepeatedToolRounds)
	for i := range rounds {
		rounds[i] = toolCallResponse("shell_exec", `{"command":"grep -n x f | awk 'NR>10'"}`)
	}
	mock := &mockChat{responses: append(rounds, answer("No matches."))}
	engine := newTestEngine(t, mock, func(cfg *types.AgentConfig) {
		cfg.MaxIterations = types.UnlimitedMaxIterations
	})
	engine.toolRegistry = agenttools.NewToolRegistry()
	executor := &varyingDurationShell{}
	engine.toolRegistry.RegisterTool(agenttools.NewShellExecTool(executor, nil))

	state := &types.AgentState{}
	_, err := engine.executeLoop(context.Background(), state, "q", emptyMessages(), nil, "sess", "msg")

	require.NoError(t, err)
	require.Equal(t, maxRepeatedToolRounds+1, mock.callCount)
	assert.Equal(t, "none", mock.opts[maxRepeatedToolRounds].ToolChoice)
	assert.Empty(t, mock.opts[maxRepeatedToolRounds].Tools)
	assert.Equal(t, maxRepeatedToolRounds, executor.calls)
	assert.True(t, state.IsComplete)
	assert.Equal(t, types.ToolLoopNoProgress, state.ToolLoopStop)
	assert.Equal(t, "No matches.", state.FinalAnswer)

	for i, opts := range mock.opts {
		want := i == repeatedToolRoundNoticeAt
		assert.Equal(t, want, hasRepeatedToolNotice(opts),
			"notice must be sent once, on the round right after the threshold (call %d)", i)
	}
}

// Polling the same call is fine while its result keeps changing.
func TestExecuteLoop_RepeatedCallsWithChangingResultsKeepRunning(t *testing.T) {
	n := maxCyclicToolRounds + 4
	rounds := make([]mockResponse, 0, n+1)
	outputs := make([]string, 0, n)
	for i := 0; i < n; i++ {
		rounds = append(rounds, toolCallResponse("probe", `{}`))
		outputs = append(outputs, fmt.Sprintf("progress %d", i))
	}
	rounds = append(rounds, answer("done"))
	mock := &mockChat{responses: rounds}
	engine := newTestEngine(t, mock, func(cfg *types.AgentConfig) {
		cfg.MaxIterations = types.UnlimitedMaxIterations
	})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(newSequenceTool("probe", outputs...))

	state := &types.AgentState{}
	_, err := engine.executeLoop(context.Background(), state, "q", emptyMessages(), nil, "sess", "msg")

	require.NoError(t, err)
	assert.Equal(t, n+1, mock.callCount)
	assert.Equal(t, "done", state.FinalAnswer)
	for i, opts := range mock.opts {
		assert.False(t, hasRepeatedToolNotice(opts), "no notice expected (call %d)", i)
	}
}

func trackTestRound(g *toolLoopGuard, calls []types.ToolCall) int {
	engine := AgentEngine{modelContext: modelcontext.NewRegistry(true)}
	messages := engine.appendToolResults(nil, types.AgentStep{ToolCalls: calls})
	g.observe(calls, messages, false)
	return g.identical
}

func TestTrackRepeatedToolRound(t *testing.T) {
	call := func(args map[string]interface{}, out string) []types.ToolCall {
		return []types.ToolCall{{Name: "shell_exec", Args: args, Result: &types.ToolResult{Success: true, Output: out}}}
	}
	a := map[string]interface{}{"command": "ls"}
	b := map[string]interface{}{"command": "pwd"}

	g := &toolLoopGuard{}
	assert.Equal(t, 1, trackTestRound(g, call(a, "")))
	assert.Equal(t, 2, trackTestRound(g, call(a, "")))
	assert.Equal(t, 1, trackTestRound(g, call(b, "")), "different arguments restart the streak")
	assert.Equal(t, 1, trackTestRound(g, call(b, "x")), "a different result restarts the streak")
	assert.Equal(t, 0, trackTestRound(g, nil), "a round without calls breaks the streak")
	assert.Equal(t, 1, trackTestRound(g, call(b, "x")))
}

// Output is not the only thing the model sees. Retrieval results ride in
// Data and screenshots in Images; a change there is progress even when the
// text output stays the same.
func TestTrackRepeatedToolRound_ModelVisibleResultFields(t *testing.T) {
	args := map[string]interface{}{"query": "q"}
	for _, tc := range []struct {
		name string
		with func(r *types.ToolResult, i int)
	}{
		{"data", func(r *types.ToolResult, i int) {
			r.Data = map[string]any{
				"display_type": "document_info",
				"documents":    []map[string]any{{"knowledge_id": "doc", "title": fmt.Sprint(i)}},
			}
		}},
		{"images", func(r *types.ToolResult, i int) {
			r.Images = []string{fmt.Sprintf("data:image/png;base64,%d", i)}
		}},
		{"output files", func(r *types.ToolResult, i int) { r.OutputFiles = []string{fmt.Sprintf("f%d", i)} }},
		{"image descriptions", func(r *types.ToolResult, i int) {
			r.Images = []string{"data:image/png;base64,same"}
			r.ImageDescriptions = []string{fmt.Sprintf("description %d", i)}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := &toolLoopGuard{}
			for i := 0; i < maxRepeatedToolRounds+1; i++ {
				r := &types.ToolResult{Success: true, Output: "ok"}
				tc.with(r, i)
				got := trackTestRound(g, []types.ToolCall{{Name: "list_documents", Args: args, Result: r}})
				assert.Equal(t, 1, got, "a changed %s is a new result (round %d)", tc.name, i)
			}
		})
	}
}

// In a round with several calls, one changed call makes the round new.
func TestTrackRepeatedToolRound_MultipleCalls(t *testing.T) {
	round := func(second string) []types.ToolCall {
		return []types.ToolCall{
			{Name: "a", Args: map[string]interface{}{}, Result: &types.ToolResult{Success: true, Output: "same"}},
			{Name: "b", Args: map[string]interface{}{}, Result: &types.ToolResult{Success: true, Output: second}},
		}
	}
	g := &toolLoopGuard{}
	assert.Equal(t, 1, trackTestRound(g, round("x")))
	assert.Equal(t, 2, trackTestRound(g, round("x")))
	assert.Equal(t, 1, trackTestRound(g, round("y")), "one changed call restarts the streak")
}

// A nil OutputFiles (not inspected) and an empty one (inspected, none found)
// tell the model different things, so they are different results.
func TestTrackRepeatedToolRound_OutputFilesNilVersusEmpty(t *testing.T) {
	round := func(files []string) []types.ToolCall {
		return []types.ToolCall{{
			Name:   "shell_exec",
			Args:   map[string]interface{}{},
			Result: &types.ToolResult{Success: true, OutputFiles: files},
		}}
	}
	g := &toolLoopGuard{}
	assert.Equal(t, 1, trackTestRound(g, round(nil)))
	assert.Equal(t, 1, trackTestRound(g, round([]string{})), "empty is not the same as nil")
	assert.Equal(t, 2, trackTestRound(g, round([]string{})))
}

// A retry gets a single hint, even when it also meets the cycle threshold.
func TestExecuteLoop_RepeatedFailedCallsGetOneNoticeThenStop(t *testing.T) {
	rounds := make([]mockResponse, maxRepeatedToolRounds)
	for i := range rounds {
		rounds[i] = failedToolResponse(fmt.Sprintf("call-%d", i))
	}
	mock := &mockChat{responses: append(rounds, answer("Browser unavailable."))}
	engine := newTestEngine(t, mock, func(cfg *types.AgentConfig) {
		cfg.MaxIterations = types.UnlimitedMaxIterations
	})
	tool := &alwaysFailingTool{BaseTool: agenttools.NewBaseTool(
		"failing_browser", "always fails in this test", json.RawMessage(`{"type":"object"}`),
	)}
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(tool)

	state := &types.AgentState{}
	_, err := engine.executeLoop(context.Background(), state, "q", emptyMessages(), nil, "sess", "msg")

	require.NoError(t, err)
	assert.Equal(t, maxRepeatedToolRounds, tool.calls)
	assert.Equal(t, types.ToolLoopRepeatedFailures, state.ToolLoopStop)
	assert.Equal(t, "Browser unavailable.", state.FinalAnswer)
	for i, opts := range mock.opts {
		assert.Equal(t, i == repeatedToolRoundNoticeAt, hasRepeatedToolNotice(opts))
	}
}

// A parent waiting on a long child task calls wait_agent again and again and
// gets the same timeout flags back each time, while the child keeps running.
// That is legitimate waiting, bounded by the collaboration runtime, so the
// repeated-round guard must neither nudge nor stop it.
func TestExecuteLoop_RepeatedWaitAgentTimeoutsKeepRunning(t *testing.T) {
	n := maxRepeatedToolRounds + 4
	rounds := make([]mockResponse, 0, n+1)
	for i := 0; i < n; i++ {
		rounds = append(rounds, toolCallResponse("wait_agent", `{"timeout_ms":30000}`))
	}
	rounds = append(rounds, answer("children finished"))
	mock := &mockChat{responses: rounds}
	engine := newTestEngine(t, mock, func(cfg *types.AgentConfig) {
		cfg.MaxIterations = types.UnlimitedMaxIterations
	})
	engine.toolRegistry = agenttools.NewToolRegistry()
	runtime, binding := engineCollaboration(t)
	_, err := runtime.Spawn(t.Context(), binding.Scope, "test", "queued", "a", "{}", "test")
	require.NoError(t, err)
	engine.SetCollaboration(binding)
	for _, tool := range agenttools.NewCollaborationTools(binding, nil) {
		engine.toolRegistry.RegisterTool(tool)
	}
	// Use elapsed wait deadlines to exercise real timeout results without sleeping.
	binding.WaitUntil = time.Now()
	waits := 0
	engine.eventBus.On(event.EventAgentToolResult, func(ctx context.Context, evt event.Event) error {
		result := evt.Data.(event.AgentToolResultData)
		if result.Success && strings.Contains(result.Output, `"timed_out":true`) {
			waits++
		}
		binding.WaitUntil = time.Now()
		if waits == n {
			return runtime.Interrupt(ctx, binding.Scope, "queued", "")
		}
		return nil
	})
	state, err := engine.Execute(t.Context(), binding.Scope.SessionID, binding.Scope.ID, "等待子任务", nil)
	require.NoError(t, err)
	assert.Equal(t, n, waits)
	assert.Equal(t, n+1, mock.callCount)
	assert.Equal(t, "children finished", state.FinalAnswer)
	for i, opts := range mock.opts {
		assert.False(t, hasRepeatedToolNotice(opts), "no notice expected while waiting (call %d)", i)
	}
}

// The same name and timeout flags without active work must still be guarded.
func TestTrackRepeatedToolRound_OnlyRealWaitBreaksTheStreak(t *testing.T) {
	engine := newTestEngine(t, nil)
	for _, tc := range []struct{ active, success bool }{{true, true}, {false, true}, {true, false}} {
		calls := []types.ToolCall{
			{Name: "shell_exec", Result: &types.ToolResult{Success: true}},
			{Name: "wait_agent", Result: &types.ToolResult{Success: tc.success}},
		}
		msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: calls})
		var g toolLoopGuard
		var stop types.ToolLoopStopReason
		for i := 0; i < maxRepeatedToolRounds; i++ {
			_, stop = g.observe(calls, msgs, tc.active)
		}
		assert.Equal(t, tc.active && tc.success, stop == "", "%+v", tc)
	}
}

func TestTrackRepeatedToolRound_PendingAttachmentDoesNotCountAsFailure(t *testing.T) {
	g := &toolLoopGuard{}
	call := types.ToolCall{
		Name: "read_file",
		Args: map[string]interface{}{"path": "attachment://doc"},
		Result: &types.ToolResult{
			AttachmentParsingPending: true,
			Error:                    "still being parsed",
		},
	}
	for i := 0; i <= maxRepeatedToolRounds; i++ {
		assert.Zero(t, trackTestRound(g, []types.ToolCall{call}))
	}
	call.Result = &types.ToolResult{Error: "could not be parsed"}
	for i := 1; i <= maxRepeatedToolRounds; i++ {
		assert.Equal(t, i, trackTestRound(g, []types.ToolCall{call}))
		assert.Equal(t, i >= repeatedToolRoundNoticeAt, g.notified)
	}
}
