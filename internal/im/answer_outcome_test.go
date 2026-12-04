package im

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type outcomeTestSession struct {
	interfaces.SessionService
	order *fullOutputOrder
}

func (s outcomeTestSession) KnowledgeQA(
	ctx context.Context, _ *types.QARequest, bus *event.EventBus,
) error {
	s.order.add("qa")
	if err := bus.Emit(ctx, event.Event{Type: event.EventAgentReferences, Data: event.AgentReferencesData{
		References: []*types.SearchResult{{ID: "quick-reference"}},
	}}); err != nil {
		return err
	}
	if err := bus.Emit(ctx, event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{
		Content: "visible answer", IsFallback: true,
	}}); err != nil {
		return err
	}
	return bus.Emit(ctx, event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{Done: true}})
}

func (s outcomeTestSession) AgentQA(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
	s.order.add("qa")
	return bus.Emit(ctx, event.Event{Type: event.EventAgentComplete, Data: event.AgentCompleteData{
		MessageID:     req.AssistantMessageID,
		FinalAnswer:   imNoAnswerFallback,
		KnowledgeRefs: []interface{}{&types.SearchResult{ID: "agent-complete-reference"}},
	}})
}

type outcomeRecordingAdapter struct {
	*fullOutputAdapter
	progress      bool
	outcomeErr    error
	outcomes      []ReplyMessage
	plainOutcomes []ReplyMessage
}

func (a *outcomeRecordingAdapter) SupportsFullOutputProgress() bool { return a.progress }

func (a *outcomeRecordingAdapter) ReceiveAnswerOutcome(
	_ context.Context, _ *IncomingMessage, reply *ReplyMessage,
) error {
	a.order.add("outcome")
	a.outcomes = append(a.outcomes, *reply)
	return a.outcomeErr
}

func (a *outcomeRecordingAdapter) SendReply(ctx context.Context, msg *IncomingMessage, reply *ReplyMessage) error {
	a.plainOutcomes = append(a.plainOutcomes, *reply)
	return a.fullOutputAdapter.SendReply(ctx, msg, reply)
}

type outcomeRecordingMessageService struct {
	fullOutputMessageService
	final types.Message
}

func (s *outcomeRecordingMessageService) UpdateMessage(_ context.Context, msg *types.Message) error {
	s.final = *msg
	return nil
}

func TestIMFinalAnswerOutcomeDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, mode, answer, reference string
		progress, agentMode, fallback bool
		startErr, finalizeErr         error
		outcomeErr                    error
		wantOrder                     []string
	}{
		{
			name: "stream", answer: "visible answer", reference: "quick-reference", fallback: true,
			wantOrder: []string{"start", "qa", "outcome", "finalize", "end"},
		},
		{
			name: "full output", mode: "full", progress: true,
			answer: "visible answer", reference: "quick-reference", fallback: true,
			wantOrder: []string{"start", "qa", "outcome", "finalize", "end"},
		},
		{
			name: "plain full delivery", mode: "full",
			answer: "visible answer", reference: "quick-reference", fallback: true,
			wantOrder: []string{"qa", "plain-reply"},
		},
		{
			name: "plain when stream creation fails", startErr: errors.New("could not start stream"),
			answer: "visible answer", reference: "quick-reference", fallback: true,
			wantOrder: []string{"start", "qa", "plain-reply"},
		},
		{
			name: "plain when stream finalization fails", finalizeErr: errors.New("could not finish stream"),
			answer: "visible answer", reference: "quick-reference", fallback: true,
			wantOrder: []string{"start", "qa", "outcome", "finalize", "end", "plain-reply"},
		},
		{
			name: "agent completion references survive observer errors", agentMode: true,
			outcomeErr: errors.New("could not observe outcome"),
			answer:     imNoAnswerFallback, reference: "agent-complete-reference",
			wantOrder: []string{"start", "qa", "outcome", "finalize", "end"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, base, _, order := newFullOutputHarness("")
			base.startErr = tc.startErr
			base.finalizeErr = tc.finalizeErr
			messages := &outcomeRecordingMessageService{}
			service.messageService = messages
			service.sessionService = outcomeTestSession{order: order}
			adapter := &outcomeRecordingAdapter{
				fullOutputAdapter: base, progress: tc.progress, outcomeErr: tc.outcomeErr,
			}
			var agent *types.CustomAgent
			if tc.agentMode {
				agent = streamExitAgent()
			}

			ctx, cancel := context.WithCancel(t.Context())
			service.executeQARequest(&qaRequest{
				ctx: ctx, cancel: cancel, userKey: "user-key",
				msg:     &IncomingMessage{Platform: PlatformFeishu, UserID: "user-1", Content: "question"},
				session: &types.Session{ID: "session-1"},
				channel: &IMChannel{OutputMode: tc.mode},
				agent:   agent,
				adapter: adapter,
			})
			require.Equal(t, tc.wantOrder, order.snapshot())
			for _, outcomes := range [][]ReplyMessage{adapter.outcomes, adapter.plainOutcomes} {
				for _, reply := range outcomes {
					require.True(t, reply.IsFinal)
					require.Equal(t, tc.answer, reply.Content)
					require.Equal(t, tc.fallback, reply.IsFallback)
					require.Len(t, reply.References, 1)
					require.Equal(t, tc.reference, reply.References[0].ID)
				}
			}
			if len(adapter.outcomes) > 0 {
				require.Equal(t, tc.answer, base.finalContent)
			}
			require.True(t, messages.final.IsCompleted)
			require.Equal(t, tc.fallback, messages.final.IsFallback)
			require.Len(t, messages.final.KnowledgeReferences, 1)
			require.Equal(t, tc.reference, messages.final.KnowledgeReferences[0].ID)
		})
	}
}
