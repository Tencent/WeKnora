package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	agenttools "github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type automationLoopWiki struct {
	interfaces.WikiPageService
}

func (automationLoopWiki) GetPageBySlug(_ context.Context, kb, slug string) (*types.WikiPage, error) {
	return &types.WikiPage{KnowledgeBaseID: kb, Slug: slug, Content: "当前内容"}, nil
}

type automationLoopModel struct {
	fakeAgentChatModel
	calls            int
	recoverAfterHint bool
}

func (m *automationLoopModel) ChatStream(
	_ context.Context, _ []chat.Message, opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.calls++
	if m.calls > 7 {
		return nil, fmt.Errorf("too many model calls")
	}
	resp := types.StreamResponse{
		ResponseType: types.ResponseTypeAnswer, Done: true,
		Usage: &types.TokenUsage{PromptTokens: 20, CompletionTokens: 1, TotalTokens: 21},
	}
	hinted := strings.Contains(opts.RuntimeNotice, `"type":"repeated_tool_calls"`)
	if opts.ToolChoice == "none" || (m.recoverAfterHint && hinted) {
		resp.Content, resp.FinishReason = "页面未修改。", "stop"
	} else {
		resp.FinishReason = "tool_calls"
		resp.ToolCalls = []types.LLMToolCall{{
			ID: fmt.Sprintf("call-%d", m.calls), Type: "function",
			Function: types.FunctionCall{
				Name:      "wiki_replace_text",
				Arguments: `{"slug":"concept/repeated","old_text":"找不到的文字","new_text":"新内容"}`,
			},
		}}
	}
	ch := make(chan types.StreamResponse, 1)
	ch <- resp
	close(ch)
	return ch, nil
}

// Exercise the scheduler, the real Wiki tool and the engine completion event.
// The same answer can follow a natural stop or forced synthesis.
func TestAutomationToolLoopOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, status, reason string
		recoverAfterHint     bool
		rounds, failures     int
	}{
		{"forced", types.AutomationRunFailed, string(types.ToolLoopRepeatedFailures), false, 6, 1},
		{"natural", types.AutomationRunSucceeded, "", true, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAutomationFixture(t)
			a := f.create(t, types.AutomationPatch{AccessLevel: ptr(types.AssistantAccessAutoWrite)})
			f.sessions.run = func(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
				registry := agenttools.NewToolRegistry()
				registry.RegisterTool(agenttools.NewWikiReplaceTextTool(
					automationLoopWiki{}, []string{"kb"}, nil, agenttools.NewWikiRouteResolver()))
				model := &automationLoopModel{recoverAfterHint: tc.recoverAfterHint}
				engine := agent.NewAgentEngine(&types.AgentConfig{MaxIterations: types.UnlimitedMaxIterations},
					model, registry, bus, nil, nil, req.Session.ID, "")
				engine.SetRunMode(req.Mode)
				_, err := engine.Execute(ctx, req.Session.ID, req.AssistantMessageID, req.Query, nil)
				return err
			}
			run, err := f.svc.RunNow(f.ctx, a.ID)
			require.NoError(t, err)
			// The model is scripted, so one scheduler tick starts all work.
			// Join the worker instead of racing the full engine against a timer.
			f.svc.tick(t.Context())
			f.svc.runWG.Wait()
			var done types.AutomationRun
			require.NoError(t, f.db.Where("id = ?", run.ID).First(&done).Error)
			require.Equal(t, tc.status, done.Status)
			require.Equal(t, tc.reason, done.Error)
			require.Equal(t, "页面未修改。", done.Answer)
			require.Equal(t, tc.failures, f.reload(t, a.ID).ConsecutiveFailures)
			var usage types.TokenUsage
			require.NoError(t, json.Unmarshal(done.Usage, &usage))
			require.Equal(t, (tc.rounds+1)*21, usage.TotalTokens)
			msg, err := f.messages.GetMessage(f.ctx, done.SessionID, done.AssistantMessageID)
			require.NoError(t, err)
			require.True(t, msg.IsCompleted)
			require.Equal(t, done.Answer, msg.Content)
			toolSteps := 0
			for _, step := range msg.AgentSteps {
				for _, call := range step.ToolCalls {
					require.Contains(t, call.Result.Error, "old_text not found")
					toolSteps++
				}
			}
			require.Equal(t, tc.rounds, toolSteps)
		})
	}
}
