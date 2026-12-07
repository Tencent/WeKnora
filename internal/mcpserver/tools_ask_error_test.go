package mcpserver

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

type failingAskSessionService struct {
	imageAskSessionService
	partial bool
	failure string
}

func (s *failingAskSessionService) KnowledgeQA(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
	return s.reply(ctx, bus, "knowledge")
}

func (s *failingAskSessionService) AgentQA(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
	return s.reply(ctx, bus, "agent")
}

func (s *failingAskSessionService) reply(ctx context.Context, bus *event.EventBus, origin string) error {
	if s.partial {
		if err := bus.EmitAndWait(ctx, event.Event{
			Type: event.EventAgentReferences,
			Data: event.AgentReferencesData{References: []*types.SearchResult{{
				ID: "chunk-1", KnowledgeID: "doc-1", Content: "Source passage",
			}}},
		}); err != nil {
			return err
		}
		if err := bus.EmitAndWait(ctx, event.Event{
			Type: event.EventAgentFinalAnswer,
			Data: event.AgentFinalAnswerData{Content: origin + " answer fragment", Done: false},
		}); err != nil {
			return err
		}
	}
	failure := errors.New(origin + " provider stream failed")
	switch s.failure {
	case "event":
		return bus.EmitAndWait(ctx, event.Event{
			Type: event.EventError, Data: event.ErrorData{Error: failure.Error()},
		})
	case "return":
		return failure
	default:
		if err := bus.EmitAndWait(ctx, event.Event{
			Type: event.EventAgentFinalAnswer,
			Data: event.AgentFinalAnswerData{Done: true},
		}); err != nil {
			return err
		}
		// Agent mode waits for completion; closing it here keeps the success
		// case from burning the completion timeout.
		return bus.EmitAndWait(ctx, event.Event{
			Type: event.EventAgentComplete, Data: event.AgentCompleteData{},
		})
	}
}

type recordingAskMessageService struct {
	imageAskMessageService
	updated *types.Message
}

func (s *recordingAskMessageService) UpdateMessage(_ context.Context, message *types.Message) error {
	saved := *message
	s.updated = &saved
	return nil
}

func TestAskReportsFailuresAfterPartialAnswer(t *testing.T) {
	for _, mode := range []struct {
		name string
		mode string
	}{
		{name: "knowledge", mode: types.AgentModeQuickAnswer},
		{name: "agent", mode: types.AgentModeSmartReasoning},
	} {
		for _, tc := range []struct {
			name    string
			partial bool
			failure string
		}{
			{name: "event error after partial answer", partial: true, failure: "event"},
			{name: "returned error after partial answer", partial: true, failure: "return"},
			{name: "error without an answer", failure: "event"},
			{name: "normal completion", partial: true},
		} {
			t.Run(mode.name+"/"+tc.name, func(t *testing.T) {
				sessions := &failingAskSessionService{partial: tc.partial, failure: tc.failure}
				messages := &recordingAskMessageService{}
				agent := &types.CustomAgent{
					ID: "agent-1", TenantID: 1,
					Config: types.CustomAgentConfig{AgentMode: mode.mode},
				}
				srv := &Server{
					kbService: &stubKBService{kbs: map[string]*types.KnowledgeBase{
						"kb-1": {ID: "kb-1", TenantID: 1},
					}},
					sessionService: sessions,
					messageService: messages,
					agentService:   &stubAgentService{agents: map[string]*types.CustomAgent{agent.ID: agent}},
				}
				ep := &types.MCPEndpoint{
					ID: "ep-1", TenantID: 1, Enabled: true, Name: "endpoint",
					DefaultAgentID: agent.ID,
					Tools:          types.StringArray{types.MCPEndpointToolAsk},
				}
				result, err := srv.handleAsk(mcpCallContext(1, ep), mcp.CallToolRequest{Params: mcp.CallToolParams{
					Arguments: map[string]any{"question": "Explain the deployment procedure"},
				}})
				require.NoError(t, err)
				require.Equal(t, tc.failure != "", result.IsError, "%#v", result)
				if tc.failure != "" {
					text := result.Content[0].(mcp.TextContent).Text
					require.Contains(t, text, mode.name+" provider stream failed")
				} else {
					structured := result.StructuredContent.(map[string]any)
					require.Equal(t, mode.name+" answer fragment", structured["answer"])
				}
				require.NotNil(t, messages.updated)
				require.True(t, messages.updated.IsCompleted, "errors still finalize the message")
				if tc.partial {
					require.Equal(t, mode.name+" answer fragment", messages.updated.Content)
					require.Len(t, messages.updated.KnowledgeReferences, 1)
				}
			})
		}
	}
}
