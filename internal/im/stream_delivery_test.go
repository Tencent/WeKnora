package im

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type deliveryMessageService struct {
	fullOutputMessageService
	saved *types.Message
}

func (s *deliveryMessageService) UpdateMessage(ctx context.Context, msg *types.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	saved := *msg
	s.saved = &saved
	return nil
}

func TestHandleMessageStreamFinalDelivery(t *testing.T) {
	cardErr := errors.New("card replacement rejected")
	sendErr := errors.New("fallback rejected")
	endErr := errors.New("card settings rejected")
	for _, tt := range []struct {
		name                 string
		finalizeErr, sendErr error
		endErr               error
		wantFallbackAttempts int
		wantErr              error
	}{
		{name: "successful card"},
		{name: "fallback delivers answer", finalizeErr: cardErr, wantFallbackAttempts: 1},
		{name: "both deliveries fail", finalizeErr: cardErr, sendErr: sendErr, wantFallbackAttempts: 1, wantErr: sendErr},
		{name: "end failure is reported without duplicate answer", endErr: endErr, wantErr: endErr},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service, adapter, _, order := newFullOutputHarness("complete final answer")
			messages := &deliveryMessageService{}
			service.messageService = messages
			adapter.finalizeErr, adapter.sendErr, adapter.endErr = tt.finalizeErr, tt.sendErr, tt.endErr
			err := service.handleMessageStream(context.Background(),
				&IncomingMessage{Platform: PlatformFeishu, UserID: "test-user", Content: "question"},
				&types.Session{ID: "test-session"}, nil, nil, nil, nil, adapter, adapter, "test-key", nil)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("delivery error = %v, want %v", err, tt.wantErr)
			}
			attempts := 0
			for _, step := range order.snapshot() {
				if step == "plain-reply" {
					attempts++
				}
			}
			if attempts != tt.wantFallbackAttempts {
				t.Fatalf("fallback attempts = %d, want %d", attempts, tt.wantFallbackAttempts)
			}
			if tt.finalizeErr != nil && tt.sendErr == nil && adapter.plainContent != "complete final answer" {
				t.Fatalf("fallback content = %q", adapter.plainContent)
			}
			if messages.saved == nil || !messages.saved.IsCompleted || messages.saved.Content != "complete final answer" {
				t.Fatalf("final answer not persisted despite delivery outcome: %+v", messages.saved)
			}
			if strings.Contains(adapter.finalContent, "思考") {
				t.Fatalf("final display still contains progress: %q", adapter.finalContent)
			}
		})
	}
}

func TestIMPreservesDocumentProvenanceForHistory(t *testing.T) {
	proof := &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: []types.ToolDocumentSource{{KnowledgeBaseID: "shared-kb", KnowledgeID: "shared-doc"}},
	}
	for _, tc := range []struct {
		name       string
		stream     bool
		agent      *types.CustomAgent
		completion event.Event
	}{
		{
			name: "streamed knowledge answer", stream: true,
			completion: event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{
				Content: "answer", Done: true, DocumentProvenance: proof,
			}},
		},
		{
			name: "whole knowledge answer",
			completion: event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{
				Content: "answer", Done: true, DocumentProvenance: proof,
			}},
		},
		{
			name:  "agent completion",
			agent: &types.CustomAgent{Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning}},
			completion: event.Event{Type: event.EventAgentComplete, Data: event.AgentCompleteData{
				FinalAnswer: "answer", DocumentProvenance: proof,
			}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service, adapter, _, _ := newFullOutputHarness("")
			messages := &deliveryMessageService{}
			service.messageService = messages
			service.replyDocuments = &imDocumentAccess{allowed: true}
			service.sessionService = &exitSessionService{run: func(ctx context.Context, bus *event.EventBus) error {
				return bus.Emit(ctx, tc.completion)
			}}
			ctx := t.Context()
			session := &types.Session{ID: "session"}
			if tc.stream {
				msg := &IncomingMessage{Platform: PlatformFeishu, UserID: "fixture-user", Content: "question"}
				require.NoError(
					t,
					service.handleMessageStream(
						ctx,
						msg,
						session,
						tc.agent,
						nil,
						nil,
						nil,
						adapter,
						adapter,
						"fixture-user",
						nil,
					),
				)
			} else {
				_, _, err := service.runQA(ctx, session, "question", tc.agent, nil, nil, nil, "fixture-user", nil)
				require.NoError(t, err)
			}
			require.NotNil(t, messages.saved)
			require.Equal(t, proof, messages.saved.ExecutionContext.DocumentProvenance)
		})
	}
}

func TestIMFinalDeliveryRechecksDocumentProof(t *testing.T) {
	proof := &types.MessageDocumentProvenance{
		Version: types.MessageDocumentSourceVersion,
		Sources: []types.ToolDocumentSource{{KnowledgeBaseID: "shared-kb", KnowledgeID: "shared-doc"}},
	}
	const answer = "document-backed answer"
	for _, mode := range []string{"stream", "full", "plain"} {
		for _, tc := range []struct {
			name     string
			allowed  bool
			expected string
		}{
			{name: "allowed", allowed: true, expected: answer},
			{name: "revoked", allowed: false, expected: imErrorFallback},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				service, adapter, _, _ := newFullOutputHarness("")
				service.replyDocuments = &imDocumentAccess{allowed: tc.allowed}
				service.sessionService = &exitSessionService{run: func(ctx context.Context, bus *event.EventBus) error {
					return bus.Emit(
						ctx,
						event.Event{Type: event.EventAgentFinalAnswer, Data: event.AgentFinalAnswerData{
							Content: answer, Done: true, DocumentProvenance: proof,
						}},
					)
				}}
				ctx := t.Context()
				session := &types.Session{ID: "session"}
				msg := &IncomingMessage{Platform: PlatformFeishu, UserID: "fixture-user", Content: "question"}
				switch mode {
				case "stream":
					require.NoError(
						t,
						service.handleMessageStream(
							ctx,
							msg,
							session,
							nil,
							nil,
							nil,
							nil,
							adapter,
							adapter,
							"fixture-user",
							nil,
						),
					)
					require.Equal(t, tc.expected, adapter.finalContent)
				case "full":
					require.NoError(
						t,
						service.handleMessageFullOutput(
							ctx,
							msg,
							session,
							nil,
							nil,
							nil,
							nil,
							adapter,
							adapter,
							"fixture-user",
							nil,
						),
					)
					require.Equal(t, tc.expected, adapter.finalContent)
				case "plain":
					require.NoError(
						t,
						service.fallbackNonStream(ctx, msg, session, nil, nil, nil, nil, adapter, "fixture-user", nil),
					)
					require.Equal(t, tc.expected, adapter.plainContent)
				}
			})
		}
	}
}
