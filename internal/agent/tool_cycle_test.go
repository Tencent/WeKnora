package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/background"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// Reproduce the page / metadata / page / live tools cycle. The first live
// lookup is useful, even though the second page read already repeated.
func TestToolLoopAlternatingLookupsSynthesizeOnce(t *testing.T) {
	m := &mockChat{}
	for i := 0; i < 12; i++ {
		resp := toolCallResponse("read_page", `{}`)
		switch i % 4 {
		case 1:
			resp = toolCallResponse("run_operation", `{"operation":"mcp_service.get_metadata"}`)
		case 3:
			resp = toolCallResponse("run_operation", `{"operation":"mcp_service.list_tools"}`)
		}
		resp.chunks[0].ToolCalls[0].ID = fmt.Sprintf("call-%d", i)
		m.responses = append(m.responses, resp)
	}
	m.responses = append(m.responses, answer("Only the catalog was available."))
	engine := newTestEngine(t, m, withMaxIterations(30))
	engine.toolRegistry = agentRegistryForTest(t, "read_page")
	engine.toolRegistry.RegisterTool(newSequenceTool("run_operation", "catalog"))
	var done int
	var completed []event.AgentCompleteData
	engine.eventBus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if evt.Data.(event.AgentFinalAnswerData).Done {
			done++
		}
		return nil
	})
	engine.eventBus.On(event.EventAgentComplete, func(_ context.Context, evt event.Event) error {
		completed = append(completed, evt.Data.(event.AgentCompleteData))
		return nil
	})

	state, err := engine.Execute(t.Context(), "s", "m", "检查目录", nil)
	require.NoError(t, err)
	require.Equal(t, 12, state.CurrentRound)
	require.Len(t, state.RoundSteps, 12)
	require.Len(t, m.calls, 13)
	for i, opts := range m.opts {
		require.Equal(t, i == 8, hasRepeatedToolNotice(opts), "call %d", i)
	}
	require.Equal(t, "none", m.opts[12].ToolChoice)
	require.Empty(t, m.opts[12].Tools)
	require.Contains(t, m.opts[12].RuntimeNotice, "final_synthesis")
	last := m.calls[12][len(m.calls[12])-1]
	require.Equal(t, "tool", last.Role)
	require.Equal(t, "call-11", last.ToolCallID)
	require.Equal(t, "catalog", last.Content)
	require.Equal(t, 1, done)
	require.Len(t, completed, 1)
	require.Equal(t, types.ToolLoopNoProgress, completed[0].ToolLoopStop)
	require.Equal(t, "Only the catalog was available.", completed[0].FinalAnswer)
}

func TestToolLoopBatchProgress(t *testing.T) {
	engine := newTestEngine(t, nil)
	var g toolLoopGuard
	observe := func(calls ...types.ToolCall) (bool, types.ToolLoopStopReason) {
		msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: calls})
		return g.observe(calls, msgs, false)
	}
	fail := types.ToolCall{Name: "edit", Result: &types.ToolResult{Error: "not found"}}
	read := types.ToolCall{Name: "read", Result: &types.ToolResult{Success: true, Output: "same"}}
	notify, stop := observe(fail, fail, fail, fail, fail, fail, read)
	require.False(t, notify)
	require.Empty(t, stop)
	for i := 1; i <= 7; i++ {
		batch := []types.ToolCall{read, fail}
		if i%2 == 0 {
			batch[0], batch[1] = batch[1], batch[0]
		}
		notify, stop = observe(batch...)
		require.Equal(t, i == 4, notify)
		require.Empty(t, stop)
	}
	// A fresh result on the would-be stopping round must get its next turn.
	read.Result.Output = "updated"
	notify, stop = observe(read, fail)
	require.False(t, notify)
	require.Empty(t, stop)
	require.Zero(t, g.repeated)
	require.False(t, g.notified)
	for i := 0; i < 2*recentToolCalls; i++ {
		read.Args = map[string]any{"page": i}
		notify, stop = observe(read)
		require.False(t, notify)
		require.Empty(t, stop)
		require.LessOrEqual(t, len(g.recent), recentToolCalls)
	}
}

func TestToolLoopPendingProgressHasFiniteGrace(t *testing.T) {
	engine := newTestEngine(t, nil)
	var g toolLoopGuard
	poll := types.ToolCall{
		Name: "run_operation", Args: map[string]any{"operation": "knowledge_base.get_copy_progress"},
		Result: &types.ToolResult{Success: true, PollPending: true, Output: "pending"},
	}
	observe := func(calls ...types.ToolCall) (bool, types.ToolLoopStopReason) {
		msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: calls})
		return g.observe(calls, msgs, false)
	}
	for _, status := range []string{"pending", "processing"} {
		poll.Result.Output = status
		for i := 0; i < maxPendingPollRounds; i++ {
			notice, stop := observe(poll)
			require.Equal(t, i == pendingPollNoticeAt, notice)
			require.Empty(t, stop)
		}
	}
	_, stop := observe(poll)
	require.Equal(t, types.ToolLoopNoProgress, stop)

	// Adding an unrelated repeated write to the batch must not buy more retries.
	g = toolLoopGuard{}
	write := types.ToolCall{Name: "edit", Result: &types.ToolResult{Error: "failed"}}
	for i := 1; i <= maxRepeatedToolRounds; i++ {
		_, stop = observe(poll, write)
		require.Equal(t, i == maxRepeatedToolRounds, stop != "")
	}
}

func TestToolLoopIgnoresDiagnosticChurn(t *testing.T) {
	for _, mode := range []string{"failure", "success", "intermittent"} {
		t.Run(mode, func(t *testing.T) {
			engine := newTestEngine(t, nil)
			var g toolLoopGuard
			for i := 0; i < 10; i++ {
				r := &types.ToolResult{Success: true, Output: "same", Data: map[string]any{"trace_id": i}}
				if mode == "failure" || (mode == "intermittent" && i%2 == 0) {
					r = &types.ToolResult{Error: fmt.Sprintf("request %d failed", i)}
				}
				calls := []types.ToolCall{{Name: "probe", Result: r}}
				msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: calls})
				_, stop := g.observe(calls, msgs, false)
				if stop != "" {
					if mode == "intermittent" {
						require.Equal(t, 10, i+1)
					} else {
						require.Equal(t, 6, i+1)
					}
					return
				}
			}
			t.Fatal("the repeated calls did not stop")
		})
	}
}

func repeatedProbeResponses(n int) []mockResponse {
	rounds := make([]mockResponse, n)
	for i := range rounds {
		rounds[i] = toolCallResponse("probe", `{}`)
		rounds[i].chunks[0].ToolCalls[0].ID = fmt.Sprintf("probe-%d", i)
	}
	return rounds
}

func TestToolLoopNewInputRestartsDetection(t *testing.T) {
	for _, when := range []string{"before hint", "during last call", "background result"} {
		t.Run(when, func(t *testing.T) {
			m := &mockChat{responses: append(repeatedProbeResponses(6), answer("done"))}
			engine := newTestEngine(t, m, withMaxIterations(6))
			engine.toolRegistry = agentRegistryForTest(t, "probe")
			const correction = "请再检查一次"
			if when == "background result" {
				deliveries := make([]background.Delivery, 7)
				deliveries[6].Text = correction
				engine.SetBackgroundRun(&fakeBackgroundRun{roundStart: deliveries})
			} else {
				sink := &delayedSteerSink{hideUntil: 7}
				sink.queued = []map[string]any{steerEntry("s1", correction)}
				if when == "before hint" {
					sink.hideUntil = 4
					engine.config.MaxIterations = 10
				}
				engine.SetSteerSink(sink)
			}
			state, err := engine.Execute(t.Context(), "s", "m", "检查", nil)
			require.NoError(t, err)
			require.Empty(t, state.ToolLoopStop)
			require.Len(t, m.opts, 7)
			require.Equal(t, when != "before hint", hasRepeatedToolNotice(m.opts[3]))
			require.NotEqual(t, "none", m.opts[6].ToolChoice)
			require.NotEmpty(t, userMessageContaining(m.calls[6], correction))
		})
	}
}

func TestToolLoopSurvivesCompaction(t *testing.T) {
	// Leave 1024 tokens above the reserve to compact a real turn with small replies.
	m := &finalSynthesisChat{mockChat: mockChat{responses: repeatedProbeResponses(6)}}
	engine := newTestEngine(t, m, withMaxIterations(-1), withMaxContextTokens(17408), withMaxCompletionTokens(2048),
		func(cfg *types.AgentConfig) { cfg.CompactionKeepRecentTokens = 256 })
	engine.toolRegistry = agenttools.NewToolRegistry()
	tool := newSequenceTool("probe", strings.Repeat("same evidence ", 320))
	engine.toolRegistry.RegisterTool(tool)
	state, err := engine.executeLoop(t.Context(), &types.AgentState{}, "q", emptyMessages(), nil, "s", "m")
	require.NoError(t, err)
	require.Positive(t, m.summaries)
	require.Len(t, m.finals, 1)
	require.Equal(t, 6, tool.calls)
	require.Equal(t, types.ToolLoopNoProgress, state.ToolLoopStop)
}

func TestToolLoopFailedSynthesisAndCancellation(t *testing.T) {
	for _, cancelAtLimit := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		m := &mockChat{responses: append(repeatedProbeResponses(6), answer(""))}
		engine := newTestEngine(t, m, withMaxIterations(-1))
		engine.toolRegistry = agentRegistryForTest(t, "probe")
		engine.eventBus.On(event.EventAgentToolResult, func(_ context.Context, evt event.Event) error {
			if cancelAtLimit && evt.Data.(event.AgentToolResultData).Iteration == 5 {
				cancel()
			}
			return nil
		})
		state := &types.AgentState{}
		_, err := engine.executeLoop(ctx, state, "q", emptyMessages(), nil, "s", "m")
		cancel()
		require.Len(t, state.RoundSteps, 6)
		if cancelAtLimit {
			require.ErrorIs(t, err, context.Canceled)
			require.Empty(t, state.FinalAnswer)
			require.Empty(t, state.ToolLoopStop)
			require.Len(t, m.calls, 6)
		} else {
			require.ErrorContains(t, err, string(types.ToolLoopNoProgress))
			require.Equal(t, repeatedToolRoundsStoppedAnswer, state.FinalAnswer)
			require.True(t, state.IsComplete)
			require.Len(t, m.calls, 7)
		}
	}
}

func TestToolLoopSuspensionAndResume(t *testing.T) {
	f := newSuspendFixture(t, "probe", false)
	m := f.engine.chatModel.(*mockChat)
	m.responses = append(repeatedProbeResponses(5), m.responses...)
	f.engine.EnableSuspension(json.RawMessage(`{"agent_id":"a1"}`))
	state := f.run(t)
	require.NotNil(t, state.Suspended)
	require.Empty(t, state.ToolLoopStop)
	require.Empty(t, state.FinalAnswer)
	require.Len(t, m.calls, 6)

	next := newSuspendFixture(t, "probe", false)
	m = next.engine.chatModel.(*mockChat)
	m.responses = []mockResponse{toolCallResponse("probe", `{}`), answer("done")}
	state, err := next.engine.Resume(t.Context(), "sess-1", "msg-1", nil, f.blocked.snapshot, answeredPrompt("call-b"))
	require.NoError(t, err)
	require.Equal(t, 1, next.first.calls)
	require.Equal(t, "done", state.FinalAnswer)
	require.Empty(t, state.ToolLoopStop)
	require.False(t, hasRepeatedToolNotice(m.opts[1]))
}
