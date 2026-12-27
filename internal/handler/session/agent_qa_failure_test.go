package session

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/background"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The service runs its actual model-configuration checks. Only unrelated
// dependencies and the last-request UI memo are substituted.
type agentFailureSessions struct {
	interfaces.SessionService
	run func(context.Context, *types.QARequest, *event.EventBus) error
}

func (s agentFailureSessions) UpdateSessionLastRequestState(
	context.Context, string, *types.SessionLastRequestState,
) error {
	return nil
}

func (s agentFailureSessions) GetSession(_ context.Context, id string) (*types.Session, error) {
	return &types.Session{ID: id, TenantID: 1}, nil
}

func (s agentFailureSessions) GetOwnedSession(ctx context.Context, id string) (*types.Session, error) {
	return s.GetSession(ctx, id)
}

func (s agentFailureSessions) AgentQA(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
	if s.run != nil {
		return s.run(ctx, req, bus)
	}
	return s.SessionService.AgentQA(ctx, req, bus)
}

// A configured model is enough to reach the rerank configuration check.
// No engine or model request should happen.
type (
	agentFailureModels        struct{ interfaces.ModelService }
	agentFailureChatInterface = chat.Chat
	agentFailureChat          struct{ agentFailureChatInterface }
)

func (agentFailureModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return &types.Model{ID: "chat", Type: types.ModelTypeKnowledgeQA}, nil
}

func (agentFailureModels) GetChatModel(context.Context, string) (chat.Chat, error) {
	return agentFailureChat{}, nil
}

type agentFailureKBs struct {
	interfaces.KnowledgeBaseService
}

func (agentFailureKBs) ListKnowledgeBases(context.Context) ([]*types.KnowledgeBase, error) {
	return nil, nil
}

type agentFailureWebProviders struct {
	interfaces.WebSearchProviderRepository
}

func (agentFailureWebProviders) GetDefault(context.Context, uint64) (*types.WebSearchProviderEntity, error) {
	return nil, nil
}

func newAgentFailureService() interfaces.SessionService {
	return service.NewSessionService(
		&config.Config{}, nil, nil, agentFailureKBs{}, nil, nil, agentFailureModels{},
		nil, nil, nil, nil, agentFailureWebProviders{}, nil, nil, nil, nil,
		nil, nil, service.HostSandboxManager{}, nil, nil, nil, nil, nil,
	)
}

// Take an independent snapshot at the actual UpdateMessage boundary.
type agentFailureMessages struct {
	interfaces.MessageService
	mu         sync.Mutex
	saved      *types.Message
	initial    *types.Message
	persistErr error
	updates    int
	indexes    int
}

func (m *agentFailureMessages) UpdateMessage(ctx context.Context, msg *types.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.updates++
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if m.persistErr != nil {
		return m.persistErr
	}
	snapshot := *msg
	m.saved = &snapshot
	return nil
}

func (m *agentFailureMessages) GetMessage(_ context.Context, _, _ string) (*types.Message, error) {
	saved, _, _ := m.snapshot()
	if saved == nil {
		return m.initial, nil
	}
	return saved, nil
}

func (m *agentFailureMessages) IndexMessageToKB(context.Context, string, string, string, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.indexes++
}

func (m *agentFailureMessages) snapshot() (*types.Message, int, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saved, m.updates, m.indexes
}

// Real in-memory stream manager, with a check for save-before-publish.
type agentFailureStream struct {
	*stream.MemoryStreamManager
	messages            *agentFailureMessages
	mu                  sync.Mutex
	completionSnapshots []*types.Message
}

func (s *agentFailureStream) AppendEvent(ctx context.Context, sessionID, msgID string, e interfaces.StreamEvent) error {
	if e.Type == types.ResponseTypeComplete {
		saved, _, _ := s.messages.snapshot()
		s.mu.Lock()
		s.completionSnapshots = append(s.completionSnapshots, saved)
		s.mu.Unlock()
	}
	return s.MemoryStreamManager.AppendEvent(ctx, sessionID, msgID, e)
}

func (s *agentFailureStream) completions() []*types.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*types.Message(nil), s.completionSnapshots...)
}

func newAgentFailureHarness(
	t *testing.T, runner agentFailureSessions, modelID string,
) (*Handler, *qaRequestContext, *agentFailureMessages, *agentFailureStream) {
	t.Helper()
	messages := &agentFailureMessages{}
	streams := &agentFailureStream{MemoryStreamManager: stream.NewMemoryStreamManager(), messages: messages}
	ctx := types.WithExecutionTenant(t.Context(), 1)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 1})
	req := &qaRequestContext{
		ctx: ctx, sessionID: "session", requestID: "request", receivedAt: time.Now(),
		query: "What is the return window?", userInput: "What is the return window?",
		session:          &types.Session{ID: "session", TenantID: 1, Title: "Title"},
		assistantMessage: &types.Message{ID: "assistant", SessionID: "session", Role: "assistant"},
		userMessageID:    "user",
		customAgent: &types.CustomAgent{
			ID: types.BuiltinSmartReasoningID, TenantID: 1,
			Config: types.CustomAgentConfig{
				AgentMode: types.AgentModeSmartReasoning, ModelID: modelID, KBSelectionMode: "all",
			},
		},
		skipSSE: true,
	}
	return &Handler{sessionService: runner, messageService: messages, streamManager: streams}, req, messages, streams
}

func agentFailureEvents(t *testing.T, streams *agentFailureStream) []interfaces.StreamEvent {
	t.Helper()
	events, _, err := streams.GetEvents(t.Context(), "session", "assistant", 0)
	require.NoError(t, err)
	return events
}

const testMissingAgentChatModel = "chat model is not configured: please set model_id on agent builtin-smart-reasoning"

func TestAgentQAConfigurationFailureEndsStreamAndPersistsError(t *testing.T) {
	for _, tc := range []struct{ name, modelID, want string }{
		{"missing chat model", "", testMissingAgentChatModel},
		{"missing rerank model", "chat", "rerank model is not configured: please set rerank_model_id on the agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, req, messages, streams := newAgentFailureHarness(t, agentFailureSessions{
				SessionService: newAgentFailureService(),
			}, tc.modelID)
			c, recorder := newTestGinContext(t, "")
			httpCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()
			c.Request = c.Request.WithContext(httpCtx)
			req.c, req.skipSSE = c, false
			h.executeQA(req, qaModeAgent, false)
			// A successful terminal write closes the live SSE by itself,
			// rather than relying on the client's deadline.
			assert.NoError(t, httpCtx.Err())
			assert.Empty(t, c.Errors)
			saved, updates, _ := messages.snapshot()
			require.NotNil(t, saved)
			assert.True(t, saved.IsCompleted)
			assert.Equal(t, tc.want, saved.Content)
			assert.Equal(t, 1, updates)
			events := agentFailureEvents(t, streams)
			require.GreaterOrEqual(t, len(events), 2)
			assert.Equal(t, types.ResponseTypeError, events[1].Type)
			assert.Equal(t, tc.want, events[1].Content)
			assert.True(t, events[1].Done)
			assert.Contains(t, recorder.Body.String(), tc.want)
			assert.Contains(t, recorder.Body.String(), `"response_type":"complete"`)
			completions := streams.completions()
			if assert.Len(t, completions, 1) {
				require.NotNil(t, completions[0], "completion must follow persistence")
				assert.True(t, completions[0].IsCompleted)
				assert.Equal(t, tc.want, completions[0].Content)
				assert.Equal(t, types.ResponseTypeComplete, events[len(events)-1].Type)
				assert.True(t, events[len(events)-1].Done)
				assert.Equal(t, tc.want, events[len(events)-1].Data["final_content"])
			}
			require.Eventually(t, func() bool {
				id, _, err := streams.GetLiveRun(t.Context(), "session")
				return err == nil && id == ""
			}, time.Second, time.Millisecond)
		})
	}
}

func TestAgentQAServiceFailureWithSaveFailureDoesNotComplete(t *testing.T) {
	h, req, messages, streams := newAgentFailureHarness(t, agentFailureSessions{
		SessionService: newAgentFailureService(),
	}, "")
	messages.persistErr = errors.New("local test database write failed")
	work, ref := agentFailureBackground(t, req)
	h.background = work
	h.executeQA(req, qaModeAgent, false)
	saved, updates, _ := messages.snapshot()
	require.Nil(t, saved)
	require.Equal(t, 1, updates)
	events := agentFailureEvents(t, streams)
	require.Equal(t, "message_persistence", events[len(events)-1].Data["stage"])
	require.True(t, events[len(events)-1].Done)
	require.Empty(t, streams.completions())
	require.ElementsMatch(t, []string{"sj_1", "sj_2", "sj_3"}, pendingIDs(t, work, ref))
}

func TestAgentQAServiceFailureRetainsPartialContentWithoutIndexing(t *testing.T) {
	h, req, messages, streams := newAgentFailureHarness(t, agentFailureSessions{
		SessionService: newAgentFailureService(),
	}, "")
	req.assistantMessage.Content = "previous output"
	h.executeQA(req, qaModeAgent, false)
	saved, updates, _ := messages.snapshot()
	require.NotNil(t, saved)
	require.Equal(t, "previous output\n\n"+testMissingAgentChatModel, saved.Content)
	require.True(t, saved.IsCompleted)
	require.Equal(t, 1, updates)
	require.Len(t, streams.completions(), 1)
	require.Never(t, func() bool {
		_, _, indexes := messages.snapshot()
		return indexes != 0
	}, 30*time.Millisecond, time.Millisecond, "failed setup is not a generated answer")
}

func TestAgentQAEngineCompletionIsNotReplacedByServiceFailure(t *testing.T) {
	for _, tc := range []struct {
		name        string
		engineError bool
		returnError bool
	}{
		{name: "normal completion"},
		{name: "engine error then completion", engineError: true},
		{name: "completion then service error", returnError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner := agentFailureSessions{run: func(
				ctx context.Context, req *types.QARequest, bus *event.EventBus,
			) error {
				if tc.engineError {
					if err := bus.Emit(ctx, event.Event{
						Type: event.EventError,
						Data: event.ErrorData{Stage: "agent_execution", Error: "engine error"},
					}); err != nil {
						return err
					}
				}
				if err := bus.Emit(ctx, event.Event{
					Type: event.EventAgentComplete,
					Data: event.AgentCompleteData{
						MessageID: req.AssistantMessageID, FinalAnswer: "engine result",
						TotalSteps: 2, ModelID: "chat", Usage: &types.TokenUsage{TotalTokens: 7},
					},
				}); err != nil {
					return err
				}
				if tc.returnError {
					return errors.New("late service error")
				}
				return nil
			}}
			h, req, messages, streams := newAgentFailureHarness(t, runner, "chat")
			h.executeQA(req, qaModeAgent, false)
			saved, updates, _ := messages.snapshot()
			require.NotNil(t, saved)
			require.True(t, saved.IsCompleted)
			require.Equal(t, "engine result", saved.Content)
			require.Equal(t, 1, updates)
			require.Len(t, streams.completions(), 1)
			events := agentFailureEvents(t, streams)
			last := events[len(events)-1]
			require.Equal(t, types.ResponseTypeComplete, last.Type)
			require.Equal(t, 2, last.Data["total_steps"])
			require.Equal(t, "chat", last.Data["model_id"])
			require.Equal(t, &types.TokenUsage{TotalTokens: 7}, last.Usage)
		})
	}
}

func TestAgentQAServiceFailurePreservesSuspendedAndDetachedRuns(t *testing.T) {
	for _, detached := range []bool{false, true} {
		t.Run(map[bool]string{false: "suspended", true: "detached"}[detached], func(t *testing.T) {
			suspension := &types.PromptSuspension{PromptID: "p", Detached: detached}
			runner := agentFailureSessions{run: func(
				ctx context.Context, req *types.QARequest, bus *event.EventBus,
			) error {
				if err := bus.Emit(ctx, event.Event{
					Type: event.EventAgentComplete,
					Data: event.AgentCompleteData{MessageID: req.AssistantMessageID, Suspended: suspension},
				}); err != nil {
					return err
				}
				return errors.New("late service error")
			}}
			h, req, messages, streams := newAgentFailureHarness(t, runner, "")
			req.assistantMessage.Content = "previous output"
			work, ref := agentFailureBackground(t, req)
			h.background = work
			h.executeQA(req, qaModeAgent, false)
			require.ElementsMatch(t, []string{"sj_1", "sj_2", "sj_3"}, pendingIDs(t, work, ref))
			saved, updates, _ := messages.snapshot()
			if detached {
				require.Nil(t, saved)
				require.Zero(t, updates)
				require.Empty(t, streams.completions())
			} else {
				require.NotNil(t, saved)
				require.False(t, saved.IsCompleted)
				require.Equal(t, types.MessageRunStateAwaitingInput, saved.RunState)
				require.Equal(t, "previous output", saved.Content)
				require.Equal(t, 1, updates)
				require.Len(t, streams.completions(), 1)
				events := agentFailureEvents(t, streams)
				last := events[len(events)-1]
				require.Equal(t, types.ResponseTypeComplete, last.Type)
				require.Equal(t, suspension, last.Data["suspended"])
			}
		})
	}
}

func TestAgentQAUserStopIsNotAServiceFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		runner := agentFailureSessions{run: func(
			ctx context.Context, req *types.QARequest, bus *event.EventBus,
		) error {
			if err := bus.Emit(ctx, event.Event{
				Type: event.EventStop,
				Data: event.StopData{SessionID: req.Session.ID, MessageID: req.AssistantMessageID},
			}); err != nil {
				return err
			}
			return ctx.Err()
		}}
		h, req, messages, streams := newAgentFailureHarness(t, runner, "")
		req.assistantMessage.Content = "partial answer"
		h.executeQA(req, qaModeAgent, false)
		saved, updates, indexes := messages.snapshot()
		require.NotNil(t, saved)
		require.True(t, saved.IsCompleted)
		require.Equal(t, "partial answer", saved.Content)
		require.Equal(t, 1, updates)
		require.Zero(t, indexes)
		for _, e := range agentFailureEvents(t, streams) {
			require.NotEqual(t, types.ResponseTypeError, e.Type)
		}
		require.Empty(t, streams.completions())
		// StopSession's marker may be observed again by either poller.
		// The watcher must exit without saving or indexing a second time.
		require.NoError(t, streams.AppendEvent(t.Context(), "session", "assistant", interfaces.StreamEvent{
			Type: types.ResponseType(event.EventStop),
			Done: true,
		}))
		time.Sleep(300 * time.Millisecond)
		synctest.Wait()
		_, updates, indexes = messages.snapshot()
		require.Equal(t, 1, updates)
		require.Zero(t, indexes)
	})
}

// A resumed state can decode correctly yet fail the engine's consistency
// check before it has entered the loop that emits EventAgentComplete.
// SessionService.AgentQA translates those engine errors into EventError and
// returns nil, so the handler cannot rely on the Go return error alone.
func TestAgentQAExecutionErrorEventWithoutCompletion(t *testing.T) {
	prompt := &types.AgentPrompt{ID: "prompt", ToolCallID: "answered-call"}
	snapshot, err := json.Marshal(agent.RunSnapshot{
		Version:      agent.RunSnapshotVersion,
		Request:      json.RawMessage(`{"query":"continue","agent_id":"builtin-smart-reasoning"}`),
		PendingRound: agent.PendingRound{Calls: []agent.PendingCall{{ID: "other-call", Name: "ask_user"}}},
	})
	require.NoError(t, err)
	// The real resume preflight, with a decoded snapshot but a stale prompt
	// association. No model or tool is invoked.
	const want = "prompt prompt answers call answered-call, run is blocked on other-call"
	runner := agentFailureSessions{run: func(
		ctx context.Context, req *types.QARequest, bus *event.EventBus,
	) error {
		_, err := (&agent.AgentEngine{}).Resume(
			ctx, req.Session.ID, req.AssistantMessageID, nil, req.Resume.Snapshot, req.Resume.Prompt)
		if err == nil || err.Error() != want {
			return errors.New("unexpected resume preflight result")
		}
		// Preserve the service's real error-event/return contract.
		_ = bus.Emit(ctx, event.Event{
			Type: event.EventError,
			Data: event.ErrorData{Stage: "agent_execution", Error: err.Error()},
		})
		return nil
	}}
	h, req, messages, streams := newAgentFailureHarness(t, runner, "chat")
	snapshot, err = h.restoreResumeUserMessages(t.Context(), req.sessionID, snapshot)
	require.NoError(t, err)
	var restored types.ResumableAgentRequest
	require.NoError(t, decodeResumableRequest(snapshot, &restored))
	req.resume = &types.AgentResume{Snapshot: snapshot, Prompt: prompt}
	req.assistantMessage.Content = "previous output"
	work, ref := agentFailureBackground(t, req)
	h.background = work
	h.executeQA(req, qaModeAgent, false)
	saved, updates, _ := messages.snapshot()
	require.NotNil(t, saved)
	assert.True(t, saved.IsCompleted)
	assert.Equal(t, "previous output\n\n"+want, saved.Content)
	assert.Equal(t, 1, updates)
	assert.Len(t, streams.completions(), 1)
	events := agentFailureEvents(t, streams)
	errorCount := 0
	for _, e := range events {
		if e.Type == types.ResponseTypeError {
			errorCount++
			assert.Equal(t, want, e.Content)
		}
	}
	assert.Equal(t, 1, errorCount)
	assert.Equal(t, types.ResponseTypeComplete, events[len(events)-1].Type)
	assert.ElementsMatch(t, []string{"sj_3"}, pendingIDs(t, work, ref))

	// ContinueStream must replay a real terminal event, even after the
	// resumed message has been persisted as completed.
	c, recorder := newTestGinContext(t, "?message_id=assistant")
	c.Params = gin.Params{{Key: "session_id", Value: "session"}}
	httpCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(httpCtx)
	h.ContinueStream(c)
	assert.NoError(t, httpCtx.Err())
	assert.Empty(t, c.Errors)
	assert.Contains(t, recorder.Body.String(), `"response_type":"complete"`)
}

func agentFailureBackground(t *testing.T, req *qaRequestContext) (*service.BackgroundWork, interfaces.SessionRef) {
	t.Helper()
	work := service.NewBackgroundWork(background.NewMemoryActivityRegistry(nil), background.NewMemoryNoticeInbox(nil))
	ref := interfaces.SessionRef{TenantID: 1, SessionID: req.sessionID}
	for _, id := range []string{"sj_1", "sj_2", "sj_3"} {
		_, err := work.Inbox.Push(t.Context(), ref, interfaces.BackgroundNotice{
			ID: id, Kind: "shell_job", Text: id, FinishedAt: time.Now(),
		})
		require.NoError(t, err)
	}
	req.assistantMessage.AgentSteps = messageCarryingNotices().AgentSteps
	return work, ref
}

// A nil return alone, or a non-execution error, is not proof that the agent
// failed. Keep the existing terminal classification until execution finishes.
func TestAgentQAWithoutExecutionErrorDoesNotSynthesizeCompletion(t *testing.T) {
	for _, stage := range []string{"", "attachment_analysis"} {
		t.Run(stage+"-no-completion", func(t *testing.T) {
			runner := agentFailureSessions{run: func(
				ctx context.Context, _ *types.QARequest, bus *event.EventBus,
			) error {
				if stage != "" {
					return bus.Emit(ctx, event.Event{
						Type: event.EventError,
						Data: event.ErrorData{Stage: stage, Error: "non-execution error"},
					})
				}
				return nil
			}}
			h, req, messages, streams := newAgentFailureHarness(t, runner, "chat")
			req.assistantMessage.Content = "previous output"
			h.executeQA(req, qaModeAgent, false)
			saved, _, _ := messages.snapshot()
			require.NotNil(t, saved)
			require.Equal(t, "previous output", saved.Content)
			require.Empty(t, streams.completions())
			// Let the independent watcher terminate after the assertion.
			require.NoError(t, streams.AppendEvent(t.Context(), "session", "assistant", interfaces.StreamEvent{
				Type: types.ResponseType(event.EventStop), Done: true,
			}))
		})
	}
}

// The actual HTTP handler accepts a stop by appending a marker, without
// directly cancelling the worker's context. Keep the test's ownership and
// message checks on the real StopSession path.
func acceptAgentFailureStop(ctx context.Context, t *testing.T, h *Handler) {
	t.Helper()
	c, recorder := newTestGinContext(t, "")
	c.Request = httptest.NewRequest(http.MethodPost, "/sessions/session/stop",
		strings.NewReader(`{"message_id":"assistant"}`)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = gin.Params{{Key: "session_id", Value: "session"}}
	c.Set(types.TenantIDContextKey.String(), uint64(1))
	h.StopSession(c)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "Generation stopped")
	assert.Empty(t, c.Errors)
}

func TestAgentQAHTTPStopWinsOverExecutionFailure(t *testing.T) {
	for _, tc := range []struct {
		name, modelID                              string
		errorEvent, stopAfterError, engineComplete bool
	}{
		{name: "missing chat model"},
		{name: "missing rerank model", modelID: "chat"},
		{name: "stop before execution error event", modelID: "chat", errorEvent: true},
		{name: "stop after execution error event", modelID: "chat", errorEvent: true, stopAfterError: true},
		{
			name: "stop after engine completion and execution error", modelID: "chat",
			errorEvent: true, stopAfterError: true, engineComplete: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				const partial = "partial answer"
				const failure = "agent failed before completion"
				var h *Handler
				runner := agentFailureSessions{SessionService: newAgentFailureService()}
				runner.run = func(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
					emitError := func() error {
						return bus.Emit(ctx, event.Event{
							Type: event.EventError,
							Data: event.ErrorData{Stage: "agent_execution", Error: failure},
						})
					}
					if tc.errorEvent {
						// Some real AgentQA failures are emitted through the event
						// bus before the service returns nil. Include a live chunk.
						if err := bus.Emit(ctx, event.Event{
							Type: event.EventAgentFinalAnswer,
							Data: event.AgentFinalAnswerData{Content: " streamed"},
						}); err != nil {
							return err
						}
					}
					if tc.engineComplete {
						// The engine loop can produce its final event before Execute/
						// Resume reports an error that AgentQA emits before returning nil.
						if err := bus.Emit(ctx, event.Event{
							Type: event.EventAgentComplete,
							Data: event.AgentCompleteData{
								MessageID: req.AssistantMessageID, FinalAnswer: " streamed",
							},
						}); err != nil {
							return err
						}
					}
					if tc.stopAfterError {
						if err := emitError(); err != nil {
							return err
						}
					}
					acceptAgentFailureStop(ctx, t, h)
					// Before the first watcher poll the HTTP stop is accepted,
					// but does not affect the service's context yet.
					assert.NoError(t, ctx.Err())
					if !tc.errorEvent {
						return runner.SessionService.AgentQA(ctx, req, bus)
					}
					if !tc.stopAfterError {
						return emitError()
					}
					return nil
				}
				var req *qaRequestContext
				var messages *agentFailureMessages
				var streams *agentFailureStream
				h, req, messages, streams = newAgentFailureHarness(t, runner, tc.modelID)
				req.assistantMessage.Content = partial
				initial := *req.assistantMessage
				messages.initial = &initial
				started := time.Now()
				h.executeQA(req, qaModeAgent, false)
				// synctest only advances time once every goroutine is blocked;
				// the QA call must finish before the 300ms stop watcher can run.
				assert.Equal(t, started, time.Now())
				saved, updates, indexes := messages.snapshot()
				require.NotNil(t, saved)
				want := partial
				if tc.errorEvent {
					want += " streamed"
				}
				assert.Equal(t, want, saved.Content)
				assert.True(t, saved.IsCompleted)
				assert.Equal(t, 1, updates)
				assert.Zero(t, indexes)
				assert.Empty(t, streams.completions())
				events := agentFailureEvents(t, streams)
				stopSeen, errorCount := false, 0
				for _, evt := range events {
					if evt.Type == types.ResponseType(event.EventStop) {
						assert.False(t, stopSeen, "one accepted stop marker")
						stopSeen = true
						assert.True(t, evt.Done)
					}
					if evt.Type == types.ResponseTypeError {
						errorCount++
						assert.False(t, stopSeen, "no execution error after accepted stop")
					}
					assert.NotEqual(t, types.ResponseTypeComplete, evt.Type)
				}
				assert.True(t, stopSeen)
				if tc.stopAfterError {
					assert.Equal(t, 1, errorCount, "the error emitted before stop is not replayed twice")
				} else {
					assert.Zero(t, errorCount)
				}
				c, recorder := newTestGinContext(t, "?message_id=assistant")
				c.Params = gin.Params{{Key: "session_id", Value: "session"}}
				httpCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
				defer cancel()
				c.Request = c.Request.WithContext(httpCtx)
				h.ContinueStream(c)
				assert.NoError(t, httpCtx.Err(), "stop ends replay without waiting for complete")
				assert.Contains(t, recorder.Body.String(), `"response_type":"stop"`)
				assert.NotContains(t, recorder.Body.String(), `"response_type":"complete"`)
				// The watcher's eventual observation of the same stop must not
				// rewrite the assistant row or index a stopped answer.
				time.Sleep(300 * time.Millisecond)
				synctest.Wait()
				saved, updates, indexes = messages.snapshot()
				assert.Equal(t, 1, updates)
				assert.Zero(t, indexes)
				assert.Equal(t, want, saved.Content)
			})
		})
	}
}

func TestContinueStreamStopsOnLiveHTTPMarker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, req, messages, streams := newAgentFailureHarness(t, agentFailureSessions{}, "")
		initial := *req.assistantMessage
		messages.initial = &initial
		require.NoError(t, streams.AppendEvent(t.Context(), req.sessionID, initial.ID, interfaces.StreamEvent{
			Type: types.ResponseTypeAnswer, Content: "partial answer",
		}))
		c, recorder := newTestGinContext(t, "?message_id=assistant")
		c.Params = gin.Params{{Key: "session_id", Value: "session"}}
		httpCtx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		defer cancel()
		c.Request = c.Request.WithContext(httpCtx)
		done := make(chan struct{})
		go func() {
			h.ContinueStream(c)
			close(done)
		}()
		// Wait until ContinueStream has replayed the initial answer and is
		// blocked in its poll loop before the real stop endpoint runs.
		synctest.Wait()
		acceptAgentFailureStop(req.ctx, t, h)
		<-done
		assert.NoError(t, httpCtx.Err())
		assert.Contains(t, recorder.Body.String(), "partial answer")
		assert.Contains(t, recorder.Body.String(), `"response_type":"stop"`)
		assert.NotContains(t, recorder.Body.String(), `"response_type":"complete"`)
	})
}
