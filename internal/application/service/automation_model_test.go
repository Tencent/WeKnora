package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type automationModels struct {
	interfaces.ModelService
	models map[string]*types.Model
}

func (m *automationModels) GetModelByID(_ context.Context, id string) (*types.Model, error) {
	return m.models[id], nil
}

func setAutomationModels(f *automationFixture) *automationModels {
	models := &automationModels{models: map[string]*types.Model{
		"one": {
			ID: "one", TenantID: automationTenant, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive,
		},
		"two": {
			ID: "two", TenantID: automationTenant, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive,
		},
	}}
	f.svc.models = models
	return models
}

func TestAutomationModelOverridePersistsAndRuns(t *testing.T) {
	f := newAutomationFixture(t)
	setAutomationModels(f)
	a := f.create(t, types.AutomationPatch{ModelID: ptr(" one ")})
	require.Equal(t, "one", f.reload(t, a.ID).ModelID)
	for _, id := range []string{"two", ""} {
		f.now = f.now.Add(time.Minute)
		_, err := f.svc.Update(f.ctx, a.ID, &types.AutomationPatch{ModelID: &id})
		require.NoError(t, err)
		require.Equal(t, id, f.reload(t, a.ID).ModelID)
		queued, err := f.svc.RunNow(f.ctx, a.ID)
		require.NoError(t, err)
		run := f.settleRun(t, queued.ID)
		require.Equal(t, types.AutomationRunSucceeded, run.Status)
		require.Equal(t, id, f.sessions.last().req.SummaryModelID)
		require.Equal(t, id, f.sessions.last().req.CustomAgent.Config.ModelID)
		require.Empty(t, f.agents.agent.Config.ModelID, "an override must not mutate the agent")
	}
}

func TestAutomationModelOverrideRejectsUnavailableModels(t *testing.T) {
	f := newAutomationFixture(t)
	models := setAutomationModels(f)
	models.models["other"] = &types.Model{
		ID: "other", TenantID: automationTenant + 1, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive,
	}
	models.models["embedding"] = &types.Model{
		ID: "embedding", TenantID: automationTenant, Type: types.ModelTypeEmbedding, Status: types.ModelStatusActive,
	}
	models.models["inactive"] = &types.Model{
		ID: "inactive", TenantID: automationTenant,
		Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusDownloading,
	}
	a := f.create(t, types.AutomationPatch{ModelID: ptr("one")})
	for _, id := range []string{"missing", "other", "embedding", "inactive"} {
		_, err := f.svc.Update(f.ctx, a.ID, &types.AutomationPatch{ModelID: &id})
		require.Error(t, err, id)
		require.Equal(t, "one", f.reload(t, a.ID).ModelID)
	}
	delete(models.models, "one")
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	run := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunFailed, run.Status)
	require.Empty(t, f.sessions.calls, "a deleted override must not silently fall back to another model")
}

func TestAutomationModelEditDoesNotChangeSuspendedRun(t *testing.T) {
	f := newAutomationFixture(t)
	setAutomationModels(f)
	a := f.create(t, types.AutomationPatch{ModelID: ptr("one")})
	f.suspendOnApproval(t, "op:knowledge.delete:kb1")
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	run := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunAwaitingApproval, run.Status)
	_, err = f.svc.Update(f.ctx, a.ID, &types.AutomationPatch{ModelID: ptr("two")})
	require.NoError(t, err)
	_, err = f.broker.Store().Transition(f.ctx, run.PendingPromptID, types.AgentPromptTransition{
		From: []string{types.AgentPromptSuspended}, To: types.AgentPromptAnswered,
		Response: types.JSON(`{"approved":true}`),
	})
	require.NoError(t, err)
	prompt, err := f.broker.Store().Get(f.ctx, run.PendingPromptID)
	require.NoError(t, err)
	require.True(t, f.svc.HandlesPrompt(f.ctx, prompt))
	run = f.settleRun(t, run.ID)
	require.Equal(t, types.AutomationRunSucceeded, run.Status)
	require.Equal(t, "one", f.sessions.last().req.SummaryModelID)
	require.Equal(t, "two", f.reload(t, a.ID).ModelID)
}

// Only the external stream transport is simulated. Message state is always
// checked through the real message service and the SQLite rows it reads.
type automationTerminalStream struct {
	interfaces.StreamManager
	mu                     sync.Mutex
	failSet                bool
	failQuery              bool
	setAckLost             bool
	failRead               bool
	failComplete           bool
	readFailures           int
	completeFailures       int
	writtenAnswers         []string
	events                 []interfaces.StreamEvent
	live                   string
	requestID              string
	resets                 int
	resetFailuresRemaining int
	resetFailures          int
	eventFactories         int
	clears                 []string
	observeComplete        func(string, string) (bool, error)
	publishedStates        []bool
	publishedReadErrors    []error
}

func (s *automationTerminalStream) SetLiveRun(_ context.Context, _ string, answer, request string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failSet {
		return errors.New("fixture SetLiveRun unavailable")
	}
	s.live, s.requestID = answer, request
	s.writtenAnswers = append(s.writtenAnswers, answer)
	if s.setAckLost {
		return errors.New("fixture SetLiveRun acknowledgement lost after write")
	}
	return nil
}

func (s *automationTerminalStream) GetLiveRun(context.Context, string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.live, s.requestID, nil
}

func (s *automationTerminalStream) ClearLiveRun(_ context.Context, _ string, answer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clears = append(s.clears, answer)
	if s.live == answer {
		s.live, s.requestID = "", ""
	}
	return nil
}

func (s *automationTerminalStream) AppendEvent(
	_ context.Context, session, answer string, evt interfaces.StreamEvent,
) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failQuery && evt.Type == types.ResponseTypeAgentQuery {
		s.failQuery = false
		return errors.New("fixture AppendEvent unavailable")
	}
	if s.failComplete && evt.Type == types.ResponseTypeComplete {
		s.completeFailures++
		return errors.New("fixture completion append unavailable")
	}
	if evt.Type == types.ResponseTypeComplete && s.observeComplete != nil {
		completed, err := s.observeComplete(session, answer)
		s.publishedStates = append(s.publishedStates, completed)
		s.publishedReadErrors = append(s.publishedReadErrors, err)
	}
	s.events = append(s.events, evt)
	return nil
}

func (s *automationTerminalStream) GetEvents(_ context.Context, _, _ string, offset int) (
	[]interfaces.StreamEvent, int, error,
) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failRead {
		s.readFailures++
		return nil, 0, errors.New("fixture events read unavailable")
	}
	if offset > len(s.events) {
		offset = len(s.events)
	}
	return append([]interfaces.StreamEvent(nil), s.events[offset:]...), len(s.events), nil
}

func (s *automationTerminalStream) ResetEvents(context.Context, string, string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resets++
	if s.resetFailuresRemaining != 0 {
		if s.resetFailuresRemaining > 0 {
			s.resetFailuresRemaining--
		}
		s.resetFailures++
		return errors.New("fixture stream reset unavailable")
	}
	s.events = nil
	return nil
}

func newAutomationRealMessageFixture(t *testing.T) (*automationFixture, interfaces.ModelRepository) {
	t.Helper()
	f := newAutomationFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.Model{}))
	f.svc.messages = NewMessageService(repository.NewMessageRepository(f.db), repository.NewSessionRepository(f.db),
		nil, nil, nil, nil, nil, nil)
	models := repository.NewModelRepository(f.db)
	for _, id := range []string{"one", "two"} {
		require.NoError(t, models.Create(f.ctx, &types.Model{
			ID: id, TenantID: automationTenant, Name: id, Type: types.ModelTypeKnowledgeQA,
			Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
		}))
	}
	// This fixture has no KB, agent or memory model pins. Keep the normal
	// deletion usage checks in the path rather than deleting SQL rows directly.
	f.svc.models = NewModelService(models, &stubKBRepoForModelDelete{}, &stubAgentRepoForModelDelete{},
		nil, nil, f.svc.tenants)
	return f, models
}

func deleteAutomationModel(t *testing.T, f *automationFixture, models interfaces.ModelRepository, id string) {
	t.Helper()
	require.NoError(t, f.svc.models.DeleteModel(f.ctx, id))
	model, err := models.GetByID(f.ctx, automationTenant, id)
	require.NoError(t, err)
	require.Nil(t, model, "the selected model must actually be unavailable in the SQL repository")
}

func readAutomationAnswer(t *testing.T, f *automationFixture, run types.AutomationRun) *types.Message {
	t.Helper()
	answer, err := f.svc.messages.GetMessage(f.ctx, run.SessionID, run.AssistantMessageID)
	require.NoError(t, err)
	var stored types.Message
	require.NoError(t, f.db.Where("id = ? AND session_id = ?", run.AssistantMessageID, run.SessionID).
		First(&stored).Error)
	require.Equal(t, stored.IsCompleted, answer.IsCompleted)
	require.Equal(t, stored.RunState, answer.RunState)
	require.Equal(t, stored.Content, answer.Content)
	require.Equal(t, run.ID, answer.RequestID)
	return answer
}

func TestAutomationTerminalMessagesUseDurableState(t *testing.T) {
	for _, scenario := range []string{
		"deleted-initial-model", "stream-set-failure", "stream-query-failure",
		"stream-marker-ackloss-read-failure", "stream-marker-ackloss-complete-failure",
		"resume-stream-reset-failure", "resume-stream-reset-once",
		"success", "awaiting-approval", "executor-error", "failure-before-allocation",
	} {
		t.Run(scenario, func(t *testing.T) {
			f, models := newAutomationRealMessageFixture(t)
			a := f.create(t, types.AutomationPatch{ModelID: ptr("one")})
			var stream *automationTerminalStream
			switch scenario {
			case "deleted-initial-model":
				deleteAutomationModel(t, f, models, "one")
			case "awaiting-approval",
				"resume-stream-reset-failure", "resume-stream-reset-once":
				f.suspendOnApproval(t, "op:knowledge.delete:kb1")
			case "stream-set-failure", "stream-query-failure",
				"stream-marker-ackloss-read-failure", "stream-marker-ackloss-complete-failure":
				stream = &automationTerminalStream{
					failSet: scenario == "stream-set-failure", failQuery: scenario == "stream-query-failure",
					setAckLost: scenario == "stream-marker-ackloss-read-failure" ||
						scenario == "stream-marker-ackloss-complete-failure",
					failRead:     scenario == "stream-marker-ackloss-read-failure",
					failComplete: scenario == "stream-marker-ackloss-complete-failure",
				}
				f.svc.streams = stream
				f.svc.Events = automationTerminalEvents(stream)
			case "executor-error":
				f.sessions.run = func(context.Context, *types.QARequest, *event.EventBus) error {
					return errors.New("fixture executor failed")
				}
			case "failure-before-allocation":
				f.svc.sessions = nil
			}
			if stream != nil {
				observeAutomationCompletion(stream, f)
			}
			queued, err := f.svc.RunNow(f.ctx, a.ID)
			require.NoError(t, err)
			run := f.settleRun(t, queued.ID)
			if scenario == "resume-stream-reset-failure" || scenario == "resume-stream-reset-once" {
				require.Equal(t, types.AutomationRunAwaitingApproval, run.Status)
				waiting := readAutomationAnswer(t, f, run)
				require.False(t, waiting.IsCompleted)
				require.Equal(t, types.MessageRunStateAwaitingInput, waiting.RunState)
				model, err := f.svc.models.GetModelByID(f.ctx, "one")
				require.NoError(t, err)
				require.Equal(t, types.ModelStatusActive, model.Status)
				stream = &automationTerminalStream{events: []interfaces.StreamEvent{
					{Type: types.ResponseTypeAgentQuery, Done: true},
					{
						Type: types.ResponseTypeComplete, Done: true,
						Data: map[string]interface{}{"final_content": "old approval segment"},
					},
				}}
				switch scenario {
				case "resume-stream-reset-failure":
					stream.resetFailuresRemaining = -1
				case "resume-stream-reset-once":
					stream.resetFailuresRemaining = 1
				}
				observeAutomationCompletion(stream, f)
				f.svc.streams = stream
				f.svc.Events = automationTerminalEvents(stream)
				ok, err := f.broker.Store().Transition(f.ctx, run.PendingPromptID, types.AgentPromptTransition{
					From: []string{types.AgentPromptSuspended}, To: types.AgentPromptAnswered,
					Response: types.JSON(`{"approved":true}`),
				})
				require.NoError(t, err)
				require.True(t, ok)
				prompt, err := f.broker.Store().Get(f.ctx, run.PendingPromptID)
				require.NoError(t, err)
				require.True(t, f.svc.HandlesPrompt(f.ctx, prompt))
				run = f.settleRun(t, run.ID)
				require.Equal(t, waiting.ID, run.AssistantMessageID)
			}
			if scenario == "failure-before-allocation" {
				require.Equal(t, types.AutomationRunFailed, run.Status)
				require.Empty(t, run.AssistantMessageID)
				var count int64
				require.NoError(t, f.db.Model(&types.Message{}).Where("request_id = ?", run.ID).Count(&count).Error)
				require.Zero(t, count)
				return
			}
			answer := readAutomationAnswer(t, f, run)
			switch scenario {
			case "success":
				require.Equal(t, types.AutomationRunSucceeded, run.Status)
				require.True(t, answer.IsCompleted)
				require.Equal(t, "done", answer.Content)
			case "awaiting-approval":
				require.Equal(t, types.AutomationRunAwaitingApproval, run.Status)
				require.False(t, answer.IsCompleted)
				require.Equal(t, types.MessageRunStateAwaitingInput, answer.RunState)
			default:
				require.Equal(t, types.AutomationRunFailed, run.Status)
				require.NotNil(t, run.FinishedAt)
				require.NotEmpty(t, run.Error)
				require.True(t, answer.IsCompleted, "a terminal failed run must close its own durable answer")
				require.Empty(t, answer.RunState)
				require.NotEmpty(t, answer.Content)
				require.Contains(t, answer.Content, run.Error)
			}
			switch scenario {
			case "deleted-initial-model":
				require.Contains(t, run.Error, "the selected chat model is unavailable")
			case "stream-set-failure":
				require.Contains(t, run.Error, "fixture SetLiveRun unavailable")
			case "stream-query-failure":
				require.Contains(t, run.Error, "fixture AppendEvent unavailable")
			case "stream-marker-ackloss-read-failure", "stream-marker-ackloss-complete-failure":
				require.Contains(t, run.Error, "fixture SetLiveRun acknowledgement lost after write")
			case "executor-error":
				require.Equal(t, "fixture executor failed", run.Error)
			case "resume-stream-reset-failure", "resume-stream-reset-once":
				require.Contains(t, run.Error, "fixture stream reset unavailable")
			}
			f.sessions.mu.Lock()
			calls := len(f.sessions.calls)
			f.sessions.mu.Unlock()
			switch scenario {
			case "resume-stream-reset-failure", "resume-stream-reset-once":
				require.Equal(t, 1, calls,
					"failed resume initialization must not enter AgentQA again")
			case "deleted-initial-model", "stream-set-failure", "stream-query-failure",
				"stream-marker-ackloss-read-failure", "stream-marker-ackloss-complete-failure":
				require.Zero(t, calls)
			}
			if stream != nil {
				if stream.failRead || stream.failComplete {
					assertAutomationFailedPublicationCleared(t, stream, answer.ID)
					return
				}
				if scenario == "resume-stream-reset-failure" {
					assertAutomationResetFailureCleared(t, stream, answer.ID)
					return
				}
				events, _, err := stream.GetEvents(f.ctx, run.SessionID, run.AssistantMessageID, 0)
				require.NoError(t, err)
				var completed []interfaces.StreamEvent
				for _, evt := range events {
					if evt.Type == types.ResponseTypeComplete {
						completed = append(completed, evt)
					}
				}
				require.Len(t, completed, 1,
					"postcommit publication should close the current stream segment exactly once")
				require.True(t, completed[0].Done)
				require.Equal(t, answer.Content, completed[0].Data["final_content"])
				stream.mu.Lock()
				states := append([]bool(nil), stream.publishedStates...)
				readErrors := append([]error(nil), stream.publishedReadErrors...)
				clears := append([]string(nil), stream.clears...)
				resets := stream.resets
				resetFailures, factories := stream.resetFailures, stream.eventFactories
				stream.mu.Unlock()
				require.Equal(t, []bool{true}, states, "the terminal frame must follow the durable message update")
				for _, readErr := range readErrors {
					require.NoError(t, readErr)
				}
				require.Contains(t, clears, answer.ID)
				if scenario == "resume-stream-reset-once" {
					require.Equal(t, 1, resetFailures)
					require.Equal(t, 2, resets,
						"postcommit recovery should clear the old segment after initialization failed")
					require.Zero(t, factories, "failed reset must return before event factory initialization")
				}
				live, _, err := stream.GetLiveRun(f.ctx, run.SessionID)
				require.NoError(t, err)
				require.Empty(t, live)
			}
		})
	}
}

func observeAutomationCompletion(stream *automationTerminalStream, f *automationFixture) {
	stream.observeComplete = func(session, answer string) (bool, error) {
		var stored types.Message
		err := f.db.Where("session_id = ? AND id = ?", session, answer).First(&stored).Error
		return stored.IsCompleted, err
	}
}

func assertAutomationFailedPublicationCleared(t *testing.T, stream *automationTerminalStream, answer string) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	require.Equal(t, []string{answer}, stream.writtenAnswers,
		"the live reservation was written before its acknowledgement failed")
	require.Equal(t, []string{answer}, stream.clears,
		"notification failure must not suppress the independent expected-ID cleanup")
	require.Empty(t, stream.live)
	require.Empty(t, stream.events, "a rejected completion must not be claimed as delivered")
	if stream.failRead {
		require.Positive(t, stream.readFailures)
	} else {
		require.Positive(t, stream.completeFailures)
	}
}

func automationTerminalEvents(stream *automationTerminalStream) func(
	context.Context, *types.Session, *types.Message, *event.EventBus,
) func(context.Context) error {
	return func(context.Context, *types.Session, *types.Message, *event.EventBus) func(context.Context) error {
		stream.mu.Lock()
		stream.eventFactories++
		stream.mu.Unlock()
		return func(context.Context) error { return nil }
	}
}

func assertAutomationResetFailureCleared(t *testing.T, stream *automationTerminalStream, answer string) {
	t.Helper()
	stream.mu.Lock()
	defer stream.mu.Unlock()
	require.Positive(t, stream.resetFailures)
	require.Zero(t, stream.eventFactories, "failed reset must return before event factory initialization")
	require.Contains(t, stream.clears, answer)
	require.Empty(t, stream.live)
	require.Empty(t, stream.publishedStates, "a failed reset must not claim a new completion was delivered")
}
