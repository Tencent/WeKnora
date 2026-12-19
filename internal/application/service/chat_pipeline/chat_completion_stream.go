package chatpipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	documentaclnative "github.com/Tencent/WeKnora/internal/documentacl/native"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

// EmptyTruncatedAnswerFallback explains an output-budget exhaustion with no answer text.
const EmptyTruncatedAnswerFallback = "Sorry, this answer hit the model's per-response output limit " +
	"before any text was produced. Try narrowing the question, or raise max_completion_tokens."

// IsLengthFinishReason reports whether a provider ended a response because its
// completion-token budget was exhausted.
func IsLengthFinishReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "length", "max_tokens", "max_output_tokens":
		return true
	default:
		return false
	}
}

// PluginChatCompletionStream implements streaming chat completion functionality
// as a plugin that can be registered to EventManager
type PluginChatCompletionStream struct {
	modelService interfaces.ModelService // Interface for model operations
	documentACL  modelDocumentChecker
}

// NewPluginChatCompletionStream creates a new PluginChatCompletionStream instance
// and registers it with the EventManager
func NewPluginChatCompletionStream(eventManager *EventManager,
	modelService interfaces.ModelService,
) *PluginChatCompletionStream {
	res := &PluginChatCompletionStream{
		modelService: modelService,
		documentACL:  eventManager.documentACL,
	}
	eventManager.Register(res)
	return res
}

// ActivationEvents returns the event types this plugin handles
func (p *PluginChatCompletionStream) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHAT_COMPLETION_STREAM}
}

// OnEvent handles streaming chat completion events
// It prepares the chat model, messages, and initiates streaming response
func (p *PluginChatCompletionStream) OnEvent(ctx context.Context,
	eventType types.EventType, chatManage *types.ChatManage, next func() *PluginError,
) *PluginError {
	pipelineInfo(ctx, "Stream", "input", map[string]interface{}{
		"session_id":     chatManage.SessionID,
		"user_question":  chatManage.UserContent,
		"history_rounds": len(chatManage.History),
		"chat_model":     chatManage.ChatModelID,
	})

	// Prepare chat model and options
	chatModel, opt, err := prepareChatModel(ctx, p.modelService, chatManage)
	if err != nil {
		return ErrGetChatModel.WithError(err)
	}

	// Prepare base messages without history

	if err := checkAnswerDocuments(ctx, chatManage, p.documentACL); err != nil {
		return ErrModelCall.WithError(err)
	}
	chatMessages, modelContext := prepareMessagesWithModelContext(ctx, chatManage)
	chatMessages = modelContext.EncodeMessages(chatMessages)
	reportModelContextLeaks(ctx, "Stream", modelContext, chatMessages)
	ctx = withPromptCacheMetadata(ctx, chatModel, chatMessages, opt, "knowledge_qa")
	pipelineInfo(ctx, "Stream", "messages_ready", map[string]interface{}{
		"message_count": len(chatMessages),
		"system_prompt": chatMessages[0].Content,
	})
	pipelineInfo(ctx, "Stream", "user_message", map[string]interface{}{
		"content": chatMessages[len(chatMessages)-1].Content,
	})
	// EventBus is required for event-driven streaming
	if chatManage.EventBus == nil {
		pipelineError(ctx, "Stream", "eventbus_missing", map[string]interface{}{
			"session_id": chatManage.SessionID,
		})
		return ErrModelCall.WithError(errors.New("EventBus is required for streaming"))
	}
	eventBus := chatManage.EventBus

	pipelineInfo(ctx, "Stream", "eventbus_ready", map[string]interface{}{
		"session_id": chatManage.SessionID,
	})

	// Initiate streaming chat model call with independent context
	pipelineInfo(ctx, "Stream", "model_call", map[string]interface{}{
		"chat_model": chatManage.ChatModelID,
	})
	modelCtx, stopModel := context.WithCancel(ctx)
	responseChan, err := chatModel.ChatStream(modelCtx, chatMessages, opt)
	if err != nil {
		stopModel()
		pipelineError(ctx, "Stream", "model_call", map[string]interface{}{
			"chat_model": chatManage.ChatModelID,
			"error":      err.Error(),
		})
		return ErrModelCall.WithError(err)
	}
	if responseChan == nil {
		stopModel()
		pipelineError(ctx, "Stream", "model_call", map[string]interface{}{
			"chat_model": chatManage.ChatModelID,
			"error":      "nil_channel",
		})
		return ErrModelCall.WithError(errors.New("chat stream returned nil channel"))
	}

	pipelineInfo(ctx, "Stream", "model_started", map[string]interface{}{
		"session_id": chatManage.SessionID,
	})

	var documentProvenance *types.MessageDocumentProvenance
	if chatManage.MessageID != "" && documentaclnative.HistorySourcesRequired(p.documentACL) {
		documentProvenance = answerDocumentProvenance(chatManage)
	}

	// Start goroutine to consume channel and emit events directly.
	// reasoning_content is routed to EventAgentThought (SSE response_type=thinking)
	// and plain answer text to EventAgentFinalAnswer, matching the Agent pipeline.
	// The goroutine monitors ctx.Done() to avoid leaking when the context is cancelled
	// and the upstream channel is not closed promptly.
	go func() {
		defer stopModel()
		answerDecoder := modelContext.StreamDecoder()
		thinkingDecoder := modelContext.StreamDecoder()
		thinkingID := fmt.Sprintf("%s-thinking", uuid.New().String()[:8])
		answerID := fmt.Sprintf("%s-answer", uuid.New().String()[:8])
		thinkingOpen := false
		answerCompleted := false
		answerProduced := false
		// Providers report usage on the final stream chunk; keep the latest
		// seen so the closing answer event can hand it to the QA turn
		// (issue #3865: the complete event carried no usage on this path).
		var turnUsage *types.TokenUsage
		// The assembler emits the finish chunk (Done, no usage) BEFORE its End
		// emission (Done, usage) — completing the turn on the first Done would
		// drop the usage trailer. The closing event is therefore stashed here
		// and emitted when the channel closes (or on cancel, where a stashed
		// answer still means the turn finished).
		var pendingClose *event.AgentFinalAnswerData

		closeThinking := func() {
			if !thinkingOpen {
				return
			}
			eventBus.Emit(ctx, types.Event{
				ID:        thinkingID,
				Type:      types.EventType(event.EventAgentThought),
				SessionID: chatManage.SessionID,
				Data: event.AgentThoughtData{
					Done: true,
				},
			})
			thinkingOpen = false
		}

		// flushDecoders drains any handle suffix the stream decoders held back to
		// bridge references split across provider chunks. Both the normal close
		// and the cancellation path must call this, otherwise a resource
		// reference in flight at teardown is silently dropped (and never
		// persisted, since the assistant message is saved from these events).
		flushDecoders := func() {
			thinkingTail := thinkingDecoder.Flush()
			if thinkingTail != "" {
				_ = eventBus.Emit(ctx, types.Event{
					ID:        thinkingID,
					Type:      types.EventType(event.EventAgentThought),
					SessionID: chatManage.SessionID,
					Data:      event.AgentThoughtData{Content: thinkingTail},
				})
			}
			answerTail := answerDecoder.Flush()
			if answerTail != "" {
				_ = eventBus.Emit(ctx, types.Event{
					ID:        answerID,
					Type:      types.EventType(event.EventAgentFinalAnswer),
					SessionID: chatManage.SessionID,
					Data:      event.AgentFinalAnswerData{Content: answerTail},
				})
			}
		}

		abortDocumentStream := func(ctx context.Context) {
			stopModel()
			// Unlike a normal close, an ACL abort must not flush buffered
			// reasoning or answer text in the decoder or SSE URL rewriter.
			_ = eventBus.Emit(ctx, types.Event{
				ID:        fmt.Sprintf("%s-error", uuid.New().String()[:8]),
				Type:      types.EventType(event.EventError),
				SessionID: chatManage.SessionID,
				Data: event.ErrorData{
					Error:     errModelDocumentAccess.Error(),
					ErrorCode: event.ErrorCodeDocumentAccessChanged,
					Stage:     "chat_completion_stream",
					SessionID: chatManage.SessionID,
				},
			})
		}

		for {
			select {
			case <-ctx.Done():
				// A cancelled request may still have buffered decoder text.
				// Revalidate before flushing it through the detached event bus.
				checkCtx, cancelCheck := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				err := checkAnswerDocuments(checkCtx, chatManage, p.documentACL)
				cancelCheck()
				if err != nil {
					abortDocumentStream(context.WithoutCancel(ctx))
					return
				}
				flushDecoders()
				closeThinking()
				if pendingClose != nil {
					// The answer finished before the cancel; close it so the
					// turn is not mistaken for a stopped one.
					if turnUsage != nil {
						pendingClose.Usage = turnUsage
					}
					_ = eventBus.Emit(ctx, types.Event{
						ID:        answerID,
						Type:      types.EventType(event.EventAgentFinalAnswer),
						SessionID: chatManage.SessionID,
						Data:      *pendingClose,
					})
					pendingClose = nil
				}
				pipelineInfo(ctx, "Stream", "context_cancelled", map[string]interface{}{
					"session_id": chatManage.SessionID,
				})
				return

			case response, ok := <-responseChan:
				if err := checkAnswerDocuments(ctx, chatManage, p.documentACL); err != nil {
					abortDocumentStream(context.WithoutCancel(ctx))
					return
				}
				if !ok {
					flushDecoders()
					closeThinking()
					if pendingClose != nil {
						if turnUsage != nil {
							pendingClose.Usage = turnUsage
						}
						_ = eventBus.Emit(ctx, types.Event{
							ID:        answerID,
							Type:      types.EventType(event.EventAgentFinalAnswer),
							SessionID: chatManage.SessionID,
							Data:      *pendingClose,
						})
						pendingClose = nil
					}
					pipelineInfo(ctx, "Stream", "channel_close", map[string]interface{}{
						"session_id": chatManage.SessionID,
					})
					return
				}

				// A stream that stopped without a finish reason is a broken
				// one, not a short answer: report it the way a read error is
				// reported instead of closing the answer as complete.
				if response.ResponseType == types.ResponseTypeAnswer && response.Done &&
					response.FinishReason == types.FinishReasonIncomplete {
					response.ResponseType = types.ResponseTypeError
					response.Content = types.StreamEndedEarlyError
				}
				if response.ResponseType == types.ResponseTypeError {
					pipelineError(ctx, "Stream", "stream_error", map[string]interface{}{
						"session_id": chatManage.SessionID,
						"error":      response.Content,
					})
					eventBus.Emit(ctx, types.Event{
						ID:        fmt.Sprintf("%s-error", uuid.New().String()[:8]),
						Type:      types.EventType(event.EventError),
						SessionID: chatManage.SessionID,
						Data: event.ErrorData{
							Error:     response.Content,
							Stage:     "chat_completion_stream",
							SessionID: chatManage.SessionID,
						},
					})
					continue
				}

				if response.ResponseType == types.ResponseTypeThinking {
					response.Content = thinkingDecoder.Feed(response.Content)
					if response.Done {
						response.Content += thinkingDecoder.Flush()
					}
					if response.Content != "" {
						thinkingOpen = true
						eventBus.Emit(ctx, types.Event{
							ID:        thinkingID,
							Type:      types.EventType(event.EventAgentThought),
							SessionID: chatManage.SessionID,
							Data: event.AgentThoughtData{
								Content: response.Content,
								Done:    false,
							},
						})
					}
					if response.Done {
						closeThinking()
					}
					continue
				}

				if response.ResponseType == types.ResponseTypeAnswer {
					if response.Usage != nil {
						turnUsage = response.Usage
					}
					// The finish chunk and the assembler's End emission both
					// arrive as Done answers; the first is stashed (below) and
					// a later one can only refresh the usage the closing event
					// will carry.
					if answerCompleted {
						continue
					}
					response.Content = answerDecoder.Feed(response.Content)
					if strings.TrimSpace(response.Content) != "" {
						answerProduced = true
					}
					if !response.Done {
						closeThinking()
						_ = eventBus.Emit(ctx, types.Event{
							ID:        answerID,
							Type:      types.EventType(event.EventAgentFinalAnswer),
							SessionID: chatManage.SessionID,
							Data:      event.AgentFinalAnswerData{Content: response.Content},
						})
						continue
					}
					// Terminal chunk: stash the closing event instead of
					// emitting it, so the usage trailer on the assembler's End
					// chunk is still ahead of us.
					response.Content += answerDecoder.Flush()
					answerCompleted = true
					truncated := IsLengthFinishReason(response.FinishReason)
					if truncated && !answerProduced {
						response.Content = EmptyTruncatedAnswerFallback
						answerProduced = true
					}
					closeThinking()
					pendingClose = &event.AgentFinalAnswerData{
						Content:            response.Content,
						Done:               true,
						Truncated:          truncated,
						DocumentProvenance: documentProvenance,
					}
				}
			}
		}
	}()

	return next()
}
