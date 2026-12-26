package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pendingTool answers every call with WaitPending, the way an attachment that
// is still being parsed or a browser login that has not happened yet does.
type pendingTool struct {
	agenttools.BaseTool
}

func (*pendingTool) Execute(context.Context, json.RawMessage) (*types.ToolResult, error) {
	return &types.ToolResult{WaitPending: true, Error: "still working"}, nil
}

// withWait adds a wait beside the tool calls of a round.
func withWait(resp mockResponse) mockResponse {
	resp.chunks[0].ToolCalls = append(resp.chunks[0].ToolCalls, types.LLMToolCall{
		ID: "wait", Type: "function",
		Function: types.FunctionCall{Name: "waiter", Arguments: `{}`},
	})
	return resp
}

func newWaitTestEngine(t *testing.T, m *mockChat, tool types.Tool) *AgentEngine {
	t.Helper()
	engine := newTestEngine(t, m, func(cfg *types.AgentConfig) {
		cfg.MaxIterations = types.UnlimitedMaxIterations
	})
	engine.toolRegistry = agenttools.NewToolRegistry()
	engine.toolRegistry.RegisterTool(tool)
	engine.toolRegistry.RegisterTool(&pendingTool{BaseTool: agenttools.NewBaseTool(
		"waiter", "test", json.RawMessage(`{"type":"object"}`))})
	return engine
}

// A wait used to wipe the detector's memory for the whole batch, so a call
// repeated beside it was never reported. The wait is still progress, so the
// turn is not stopped while one is there, but the model is now told about the
// other calls in the batch.
func TestExecuteLoop_RepeatedCallBesideAWaitGetsTheNotice(t *testing.T) {
	n := maxRepeatedToolRounds + 2
	cases := []struct {
		name  string
		tool  types.Tool
		round func(int) mockResponse
	}{
		{
			name:  "succeeding call",
			tool:  newSequenceTool("probe", "no matches"),
			round: func(int) mockResponse { return toolCallResponse("probe", `{"q":"x"}`) },
		},
		{
			name: "failing call",
			tool: &alwaysFailingTool{BaseTool: agenttools.NewBaseTool(
				"failing_browser", "always fails in this test", json.RawMessage(`{"type":"object"}`))},
			round: func(i int) mockResponse { return failedToolResponse(fmt.Sprintf("call-%d", i)) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &mockChat{}
			for i := 0; i < n; i++ {
				m.responses = append(m.responses, withWait(tc.round(i)))
			}
			m.responses = append(m.responses, answer("done waiting"))
			engine := newWaitTestEngine(t, m, tc.tool)

			state := &types.AgentState{}
			_, err := engine.executeLoop(context.Background(), state, "q", emptyMessages(), nil, "sess", "msg")

			require.NoError(t, err)
			assert.Equal(t, "done waiting", state.FinalAnswer)
			assert.Empty(t, state.ToolLoopStop, "a wait is in play: the turn must not be cut short")
			require.Len(t, m.opts, n+1)
			for i, opts := range m.opts {
				assert.Equal(t, i == repeatedToolRoundNoticeAt, hasRepeatedToolNotice(opts), "call %d", i)
			}
		})
	}
}

// The calls beside a wait keep their place in the history: the wait is not
// part of the round, and once it is over the next round is judged against
// everything that came before it.
func TestTrackRepeatedToolRound_WaitKeepsTheHistoryOfTheOtherCalls(t *testing.T) {
	engine := newTestEngine(t, nil)
	probe := types.ToolCall{
		Name: "probe", Args: map[string]interface{}{"q": "x"},
		Result: &types.ToolResult{Success: true, Output: "no matches"},
	}
	waits := []struct {
		name            string
		call            types.ToolCall
		waitingForChild bool
	}{
		{
			name: "attachment wait",
			call: types.ToolCall{
				Name: "waiter", Result: &types.ToolResult{WaitPending: true, Error: "still being parsed"},
			},
		},
		{
			name: "child agent wait",
			call: types.ToolCall{
				Name: "wait_agent", Args: map[string]interface{}{"timeout_ms": 30000},
				Result: &types.ToolResult{Success: true, Output: `{"timed_out":true}`},
			},
			waitingForChild: true,
		},
	}
	for _, w := range waits {
		t.Run(w.name, func(t *testing.T) {
			batch := []types.ToolCall{probe, w.call}
			msgs := engine.appendToolResults(nil, types.AgentStep{ToolCalls: batch})
			g := &toolLoopGuard{}
			for i := 1; i < maxRepeatedToolRounds; i++ {
				notify, stop := g.observe(batch, msgs, w.waitingForChild)
				assert.Empty(t, stop, "round %d: a wait is in play", i)
				assert.Equal(t, i == repeatedToolRoundNoticeAt, notify, "round %d", i)
				assert.Equal(t, i, g.identical, "round %d: the wait is not part of the round", i)
			}

			alone := []types.ToolCall{probe}
			_, stop := g.observe(alone, engine.appendToolResults(nil, types.AgentStep{ToolCalls: alone}), false)

			assert.Equal(t, types.ToolLoopNoProgress, stop, "the wait must not have wiped the probe's history")
		})
	}
}
