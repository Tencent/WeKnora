package service

import (
	"context"
	"testing"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// optionsCaptureChatModel records the options the chat pipeline sends to the model.
type optionsCaptureChatModel struct {
	captureChatModel
	opts *chat.ChatOptions
}

func (m *optionsCaptureChatModel) ChatStream(
	ctx context.Context,
	messages []chat.Message,
	opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.opts = opts
	return m.captureChatModel.ChatStream(ctx, messages, opts)
}

// Knowledge QA must forward the sampling options set under conversation.summary
// in config.yaml; it used to copy only temperature and drop the rest.
func TestKnowledgeQASendsConfiguredSamplingOptions(t *testing.T) {
	ctx, svc, models := sharedChatFixture()
	model := &optionsCaptureChatModel{}
	models.chatModel = model
	svc.cfg = &config.Config{Conversation: &config.ConversationConfig{Summary: &config.SummaryConfig{
		Temperature:                        0.7,
		TopP:                               0.8,
		PresencePenalty:                    1.5,
		FrequencyPenalty:                   0.2,
		Seed:                               42,
		MaxCompletionTokens:                1024,
		DocumentSummaryMaxCompletionTokens: 4096,
	}}}
	svc.eventManager = chatpipeline.NewEventManager()
	chatpipeline.NewPluginChatCompletionStream(svc.eventManager, models)

	bus := event.NewEventBus()
	done := make(chan struct{}, 1)
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		if evt.Data.(event.AgentFinalAnswerData).Done {
			done <- struct{}{}
		}
		return nil
	})
	err := svc.KnowledgeQA(ctx, &types.QARequest{
		Session: &types.Session{ID: "session-b", TenantID: 2}, TurnLeaseHeld: true,
		KnowledgeBaseIDs: []string{"shared"}, Query: "question",
	}, bus)
	require.NoError(t, err)
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("answer stream did not finish")
	}

	require.NotNil(t, model.opts)
	require.Equal(t, 0.7, model.opts.Temperature)
	require.Equal(t, 0.8, model.opts.TopP)
	require.Equal(t, 1.5, model.opts.PresencePenalty)
	require.Equal(t, 0.2, model.opts.FrequencyPenalty)
	require.Equal(t, 42, model.opts.Seed)
	require.Equal(t, 1024, model.opts.MaxCompletionTokens,
		"KB-QA keeps the answer limit; the document summary budget is separate")
}
