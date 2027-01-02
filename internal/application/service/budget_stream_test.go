package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/modelgov"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type budgetBlockedChat struct{ captureChatModel }

func (*budgetBlockedChat) ChatStream(
	context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, modelgov.ErrBudget
}

type budgetAgentService struct{ *agentService }

func (*budgetAgentService) CreateAgentEngine(
	_ context.Context, cfg *types.AgentConfig, model chat.Chat, _ rerank.Reranker,
	bus *event.EventBus, sessionID, _ string,
) (interfaces.AgentEngine, error) {
	return agent.NewAgentEngine(
		cfg, model, tools.NewToolRegistry(), bus, nil, nil, sessionID, "Answer.",
	), nil
}

func TestBudgetAgentQAEmitsOneError(t *testing.T) {
	ctx := types.WithExecutionTenant(t.Context(), 1)
	svc := &sessionService{
		cfg: &config.Config{}, agentService: &budgetAgentService{}, messageRepo: &historyRepo{},
		webSearchProviderRepo: &sharedAgentWebSearchRepo{},
		modelService: &stubModelService{
			chatModel: &budgetBlockedChat{},
			modelsByID: map[string]*types.Model{
				"test": {ID: "test", TenantID: 1, Type: types.ModelTypeKnowledgeQA},
			},
		},
	}
	req := &types.QARequest{
		Session: &types.Session{ID: "s", TenantID: 1}, AssistantMessageID: "m", Query: "hello",
		CustomAgent: &types.CustomAgent{TenantID: 1, Config: types.CustomAgentConfig{
			ModelID: "test", AgentMode: types.AgentModeSmartReasoning,
			KBSelectionMode: "none", MaxIterations: 1,
		}},
	}
	bus := event.NewEventBus()
	var codes []string
	bus.On(event.EventError, func(_ context.Context, ev event.Event) error {
		codes = append(codes, ev.Data.(event.ErrorData).ErrorCode)
		return nil
	})
	require.NoError(t, svc.AgentQA(ctx, req, bus))
	require.Equal(t, []string{"MODEL_BUDGET_EXCEEDED"}, codes)
}

func TestBudgetFallbackStream(t *testing.T) {
	bus := event.NewEventBus()
	var events []event.Event
	for _, kind := range []event.EventType{event.EventError, event.EventAgentFinalAnswer} {
		bus.On(kind, func(_ context.Context, ev event.Event) error {
			events = append(events, ev)
			return nil
		})
	}
	cm := &types.ChatManage{}
	cm.EventBus = bus.AsEventBusInterface()
	cm.FallbackResponse = "fixed: no matches"
	_, reg := prepareFallbackMessages(cm, "test")
	ch := make(chan types.StreamResponse, 1)
	ch <- types.StreamResponse{
		ResponseType: types.ResponseTypeError,
		StreamCause:  modelgov.ErrBudget,
		Content:      modelgov.ErrBudget.Error(),
		NoReplay:     true,
		Done:         true,
		FinishReason: types.FinishReasonIncomplete,
	}
	close(ch)
	(&sessionService{}).consumeFallbackStream(t.Context(), cm, ch, reg)
	require.Len(t, events, 1)
	require.Equal(t, event.EventError, events[0].Type)
	require.Equal(t, "MODEL_BUDGET_EXCEEDED", events[0].Data.(event.ErrorData).ErrorCode)
}
