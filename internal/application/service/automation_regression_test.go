package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/agent/collaboration"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestAutomationDelegatedExecutionKeepsIdentity(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		t.Run(fmt.Sprintf("inherited=%t", inherited), func(t *testing.T) {
			svc, agents, _, ctx := collaborationService(t)
			via := types.AutomationActingVia("scheduled-task")
			parent := types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalWebUser, ID: "u", ActingVia: via})
			parent = types.WithRunMode(parent, types.RunModeDeferred)
			var snapshot string
			var err error
			if inherited {
				parent = context.WithValue(parent, childSourceKey{}, childSource{Agent: agents.agent, ModelID: "model"})
				snapshot, err = inheritedChildSnapshot(
					parent,
					&types.AgentConfig{AssistantAccess: types.AssistantAccessAutoWrite},
					nil,
				)
			} else {
				snapshot, err = svc.resolve(parent, "a", types.AssistantAccessAutoWrite)
			}
			require.NoError(t, err)
			scope := collaboration.Scope{TenantID: automationTenant, UserID: "u", SessionID: "parent", ID: "answer"}
			require.NoError(t, svc.Runtime.Store.Ensure(ctx, scope))
			_, err = svc.Runtime.Spawn(ctx, scope, "spawn", "child", "a", snapshot, "work")
			require.NoError(t, err)
			require.NoError(t, svc.Runtime.Store.Change(ctx, scope, func(g *collaboration.Group) error {
				r := g.Members[0].Runs[0]
				r.State = "running"
				r.Owner = "worker"
				r.Lease = time.Now().Add(time.Minute)
				return nil
			}))
			called := false
			svc.Bind(
				&collaborationSessions{
					run: func(child context.Context, req *types.QARequest, bus *event.EventBus) error {
						called = true
						require.Equal(t, via, types.ActingViaFromContext(child))
						require.Equal(t, types.RunModeDeferred, req.Mode)
						require.False(t, req.Mode.Attended(), "ask_user must stay unavailable")
						_, _, err := automationOwner(child)
						require.Error(t, err, "delegation must not bypass the automation management guard")
						return complete(child, bus, event.AgentCompleteData{FinalAnswer: "done"})
					},
				},
			)
			g, err := svc.Runtime.Store.Read(ctx, scope)
			require.NoError(t, err)
			// A scheduler starts from its own context, not the parent's request context.
			_, err = svc.run(
				context.Background(),
				collaboration.Work{Scope: scope, Member: *g.Members[0], Run: *g.Members[0].Runs[0]},
			)
			require.NoError(t, err)
			require.True(t, called)
		})
	}
}

func TestAutomationCancelStopsDelegationAndRecovery(t *testing.T) {
	f := newAutomationFixture(t)
	require.NoError(t, f.db.AutoMigrate(&collaboration.Record{}))
	delegated := NewAgentCollaboration(f.db, f.agents, f.messages, f.users, f.members, f.svc.tenants)
	f.svc.StopDelegation = delegated.StopOwned
	a := f.create(t, types.AutomationPatch{})
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	entered := make(chan collaboration.Scope, 1)
	f.sessions.run = func(ctx context.Context, req *types.QARequest, _ *event.EventBus) error {
		scope := collaboration.Scope{
			TenantID:  automationTenant,
			UserID:    "u",
			SessionID: req.Session.ID,
			ID:        req.AssistantMessageID,
		}
		b, err := delegated.Runtime.AcquireParent(ctx, scope)
		if err != nil {
			return err
		}
		_, err = delegated.Runtime.Spawn(b.Context(ctx), scope, "spawn", "child", "a", "{}", "work")
		if err != nil {
			return err
		}
		_, err = delegated.Runtime.Spawn(b.Context(ctx), scope, "spawn-running", "running_child", "a", "{}", "work")
		if err != nil {
			return err
		}
		if err = delegated.Runtime.Store.Change(b.Context(ctx), scope, func(g *collaboration.Group) error {
			r := g.Members[1].Runs[0]
			r.State, r.Owner, r.Lease = "running", "remote-worker", time.Now().Add(time.Minute)
			return nil
		}); err != nil {
			return err
		}
		saved := resumableAgentRequest(ctx, req)
		data, err := json.Marshal(
			agent.RunSnapshot{Version: agent.RunSnapshotVersion, Request: mustJSON(t, saved), CollaborationWait: true},
		)
		if err != nil {
			return err
		}
		if err = b.SaveWait(ctx, data, time.Now().Add(time.Minute)); err != nil {
			return err
		}
		entered <- scope
		<-ctx.Done()
		// Exercise the same cleanup as an engine cancelled while in wait_agent.
		b.End(true)
		return ctx.Err()
	}
	require.NoError(t, f.svc.startQueued(f.ctx, f.now))
	var scope collaboration.Scope
	select {
	case scope = <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("run did not start")
	}
	_, err = f.svc.CancelRun(f.ctx, queued.ID)
	require.NoError(t, err)
	done := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunCancelled, done.Status)
	g, err := delegated.Runtime.Store.Read(f.ctx, scope)
	require.NoError(t, err)
	require.NotEqual(t, "active", g.Status)
	require.Nil(t, g.ParentWait, "cancelled checkpoints must not be recovered")
	require.True(t, g.Members[0].Runs[0].CancelRequested)
	require.Equal(t, "cancelled", g.Members[0].Runs[0].State)
	require.True(t, g.Members[1].Runs[0].CancelRequested)
	require.ErrorIs(t, delegated.Runtime.CheckOwner(f.ctx, collaboration.Work{
		Scope: scope, Member: *g.Members[1], Run: *g.Members[1].Runs[0],
	}), collaboration.ErrConflict, "a remote child must lose permission to execute tools immediately")
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	require.NoError(t, err)
	return data
}

func TestAutomationParentRecoveryDoesNotEscapeScheduler(t *testing.T) {
	svc, _, messages, ctx := collaborationService(t)
	scope := collaboration.Scope{TenantID: automationTenant, UserID: "u", SessionID: "parent", ID: "answer"}
	b, err := svc.Runtime.AcquireParent(ctx, scope)
	require.NoError(t, err)
	t.Cleanup(func() { b.End(false) })
	require.NoError(t, messages.UpdateMessage(ctx, &types.Message{ID: scope.ID, SessionID: scope.SessionID}))
	svc.streams = &collaborationStreams{}
	svc.ParentEvents = func(
		context.Context, *types.Session, *types.Message, *event.EventBus,
	) func(context.Context) error {
		return func(context.Context) error { return nil }
	}
	called := false
	svc.Bind(
		&collaborationSessions{
			run: func(context.Context, *types.QARequest, *event.EventBus) error { called = true; return nil },
		},
	)
	ctx = types.WithPrincipal(
		ctx,
		types.Principal{Type: types.PrincipalWebUser, ID: "u", ActingVia: types.AutomationActingVia("a")},
	)
	req := resumableAgentRequest(
		ctx,
		&types.QARequest{CustomAgent: &types.CustomAgent{ID: "a"}, Mode: types.RunModeDeferred},
	)
	snapshot := mustJSON(
		t,
		agent.RunSnapshot{Version: agent.RunSnapshotVersion, Request: mustJSON(t, req), CollaborationWait: true},
	)
	err = svc.resumeParent(context.Background(), b, snapshot)
	require.ErrorContains(t, err, "scheduler-owned parent")
	require.False(t, called)
}

func TestAutomationStartSerializesDifferentRunsAcrossInstances(t *testing.T) {
	f := newAutomationFixture(t)
	a := f.create(t, types.AutomationPatch{OverlapPolicy: ptr(types.AutomationPolicyQueue)})
	rows := []*types.AutomationRun{
		{
			AutomationID: a.ID,
			TenantID:     automationTenant,
			ScheduledAt:  f.now.Add(-time.Hour),
			TriggerKind:  types.AutomationRunSchedule,
			Status:       types.AutomationRunQueued,
			Resume:       true,
		},
		{
			AutomationID: a.ID,
			TenantID:     automationTenant,
			ScheduledAt:  f.now,
			TriggerKind:  types.AutomationRunSchedule,
			Status:       types.AutomationRunQueued,
		},
	}
	for _, r := range rows {
		require.NoError(t, f.db.Create(r).Error)
	}
	// A separate connection pool represents another scheduler process.
	db, err := gorm.Open(
		sqlite.Open(f.db.Dialector.(*sqlite.Dialector).DSN),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
	)
	require.NoError(t, err)
	raw, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	other := &AutomationService{db: db, instance: "second-instance"}
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	for _, db := range []*gorm.DB{f.db, db} {
		require.NoError(t, db.Callback().Query().After("gorm:query").Register("admission_barrier", func(db *gorm.DB) {
			if n, ok := db.Statement.Dest.(*int64); ok && *n == 0 && db.Statement.Table == "automation_runs" &&
				strings.Contains(db.Statement.SQL.String(), "count(*)") {
				arrived <- struct{}{}
				<-release
			}
		}))
	}
	var wg sync.WaitGroup
	wg.Add(2)
	started := make([]bool, 2)
	errs := make([]error, 2)
	go func() { defer wg.Done(); started[0], errs[0] = f.svc.startRun(f.ctx, rows[0], f.now) }()
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("first admission did not reach check")
	}
	go func() { defer wg.Done(); started[1], errs[1] = other.startRun(f.ctx, rows[1], f.now) }()
	// The old implementation lets both count queries observe zero. With the
	// automation lock the second query cannot run until the first commits.
	select {
	case <-arrived:
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.True(t, started[0])
	require.False(t, started[1])
	var active int64
	require.NoError(
		t,
		f.db.Model(&types.AutomationRun{}).
			Where("automation_id = ? AND status = ?", a.ID, types.AutomationRunRunning).
			Count(&active).
			Error,
	)
	require.EqualValues(t, 1, active)
}

func TestAutomationQueuedRunsSkipBlockedHead(t *testing.T) {
	f := newAutomationFixture(t)
	for i := 0; i < 16; i++ {
		a := f.create(
			t,
			types.AutomationPatch{
				Name:          ptr(fmt.Sprintf("blocked%d", i)),
				OverlapPolicy: ptr(types.AutomationPolicyQueue),
			},
		)
		for j, status := range []string{types.AutomationRunAwaitingApproval, types.AutomationRunQueued} {
			require.NoError(
				t,
				f.db.Create(
					&types.AutomationRun{
						AutomationID: a.ID,
						TenantID:     automationTenant,
						ScheduledAt:  f.now.Add(time.Duration(j-2) * time.Hour),
						TriggerKind:  types.AutomationRunSchedule,
						Status:       status,
					},
				).Error,
			)
		}
	}
	a := f.create(t, types.AutomationPatch{Name: ptr("runnable")})
	r, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	require.NoError(t, f.svc.startQueued(context.Background(), f.now))
	require.Eventually(t, func() bool {
		var row types.AutomationRun
		return f.db.First(&row, "id = ?", r.ID).Error == nil && row.Status == types.AutomationRunSucceeded &&
			len(f.svc.slots) == 0
	}, 5*time.Second, 10*time.Millisecond)
}

func TestAutomationApprovalReconciliationVisitsEveryBatch(t *testing.T) {
	f := newAutomationFixture(t)
	f.svc.cfg.MaxPerTenant = 200
	var expired, answered *types.AutomationRun
	for i := 0; i < 102; i++ {
		timeout := 10080
		updated := f.now.Add(-time.Hour)
		if i == 100 {
			timeout = 5
			updated = f.now.Add(-10 * time.Minute)
		}
		a := f.create(
			t,
			types.AutomationPatch{Name: ptr(fmt.Sprintf("approval%d", i)), ApprovalTimeoutMinutes: ptr(timeout)},
		)
		status := types.AgentPromptSuspended
		if i == 0 || i == 101 {
			status = types.AgentPromptAnswered
		}
		p := &types.AgentPrompt{ID: fmt.Sprintf("p%d", i), Status: status}
		require.NoError(t, f.broker.Store().Create(f.ctx, p))
		r := &types.AutomationRun{
			ID:              fmt.Sprintf("run-%03d", i),
			AutomationID:    a.ID,
			TenantID:        automationTenant,
			ScheduledAt:     updated,
			TriggerKind:     types.AutomationRunSchedule,
			Status:          types.AutomationRunAwaitingApproval,
			PendingPromptID: p.ID,
			UpdatedAt:       updated,
		}
		require.NoError(t, f.db.Create(r).Error)
		if i == 100 {
			expired = r
		}
		if i == 101 {
			answered = r
		}
	}
	require.NoError(t, f.svc.reconcileAwaiting(f.ctx, f.now))
	require.NoError(t, f.db.First(expired, "id = ?", expired.ID).Error)
	require.Equal(t, types.AutomationRunFailed, expired.Status)
	require.NoError(t, f.db.First(answered, "id = ?", answered.ID).Error)
	require.Equal(t, types.AutomationRunQueued, answered.Status)
	require.True(t, answered.Resume)
}

func TestAutomationApprovalResumeUsesRemainingExecutionBudget(t *testing.T) {
	f := newAutomationFixture(t)
	f.svc.cfg.DefaultMaxDuration = time.Second
	a := f.create(t, types.AutomationPatch{})
	f.suspendOnApproval(t, "op:x")
	original := f.sessions.run
	f.sessions.run = func(ctx context.Context, req *types.QARequest, bus *event.EventBus) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(600 * time.Millisecond):
		}
		return original(ctx, req, bus)
	}
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	suspended := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunAwaitingApproval, suspended.Status)
	// Approval waiting is free, even across service restarts.
	f.now = f.now.Add(12 * time.Hour)
	restarted := NewAutomationService(
		f.db,
		f.agents,
		f.users,
		f.members,
		f.svc.tenants,
		f.messages,
		f.svc.grants,
		f.svc.notices,
		f.svc.models,
	)
	restarted.Configure(AutomationConfig{DefaultMaxDuration: time.Second})
	restarted.now = func() time.Time { return f.now }
	restarted.Bind(f.sessions, f.broker, nil, nil)
	f.svc = restarted
	ok, err := f.broker.Store().Transition(f.ctx, suspended.PendingPromptID, types.AgentPromptTransition{
		From:     []string{types.AgentPromptSuspended},
		To:       types.AgentPromptAnswered,
		Response: types.JSON(`{"approved":true}`),
	})
	require.NoError(t, err)
	require.True(t, ok)
	resumed := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunFailed, resumed.Status)
	require.Contains(t, resumed.Error, "longer than 1s")
	require.NotNil(t, f.sessions.last().req.Resume, "waiting time must not exhaust the execution budget")
}

func TestAutomationStaleFinalizerDoesNotCancelResumedDelegation(t *testing.T) {
	f := newAutomationFixture(t)
	_, r, _ := boundAutomationGuardRun(t, f)
	stopped := false
	f.svc.StopDelegation = func(context.Context, uint64, string, string, string) error { stopped = true; return nil }
	ok, err := f.svc.finishRun(
		f.ctx,
		r,
		[]string{types.AutomationRunAwaitingApproval},
		types.AutomationRunFailed,
		"stale timeout",
		nil,
	)
	require.NoError(t, err)
	require.False(t, ok)
	require.False(t, stopped)
	ok, err = f.svc.finishRun(
		f.ctx,
		r,
		[]string{types.AutomationRunRunning},
		types.AutomationRunNeedsAttention,
		"executor lost",
		nil,
	)
	require.NoError(t, err)
	require.True(t, ok)
	require.True(t, stopped)
}

func boundAutomationGuardRun(t *testing.T, f *automationFixture) (
	*types.Automation, *types.AutomationRun, *types.Message,
) {
	t.Helper()
	a := f.create(t, types.AutomationPatch{})
	run, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	claimed, err := f.svc.startRun(f.ctx, run, f.now)
	require.NoError(t, err)
	require.True(t, claimed)
	session, err := f.svc.runSession(f.ctx, a, run)
	require.NoError(t, err)
	_, answer, err := f.svc.startMessages(f.ctx, run, session, "guarded question")
	require.NoError(t, err)
	return a, run, answer
}

type automationGuardStreams struct {
	*stream.MemoryStreamManager
	mu                      sync.Mutex
	appends, resets, clears int
}

func (s *automationGuardStreams) AppendEvent(ctx context.Context, sessionID, messageID string,
	event interfaces.StreamEvent,
) error {
	s.mu.Lock()
	s.appends++
	s.mu.Unlock()
	return s.MemoryStreamManager.AppendEvent(ctx, sessionID, messageID, event)
}

func (s *automationGuardStreams) ResetEvents(ctx context.Context, sessionID, messageID string) error {
	s.mu.Lock()
	s.resets++
	s.mu.Unlock()
	return s.MemoryStreamManager.ResetEvents(ctx, sessionID, messageID)
}

func (s *automationGuardStreams) ClearLiveRun(ctx context.Context, sessionID, messageID string) error {
	s.mu.Lock()
	s.clears++
	s.mu.Unlock()
	return s.MemoryStreamManager.ClearLiveRun(ctx, sessionID, messageID)
}

func (s *automationGuardStreams) mutations() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appends + s.resets + s.clears
}

func guardAutomationStreams(f *automationFixture) *automationGuardStreams {
	streams := &automationGuardStreams{MemoryStreamManager: stream.NewMemoryStreamManager()}
	f.svc.streams = streams
	return streams
}

func TestAutomationTerminalMessageFailureRollsBackAndLeaseRecoveryDoesNotReplay(t *testing.T) {
	f := newAutomationFixture(t)
	a, run, answer := boundAutomationGuardRun(t, f)
	streams := guardAutomationStreams(f)
	require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
	require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_terminal_message BEFORE UPDATE OF is_completed ON messages
		BEGIN SELECT RAISE(FAIL, 'forced message completion failure'); END`).Error)
	stopped := 0
	f.svc.StopDelegation = func(context.Context, uint64, string, string, string) error { stopped++; return nil }
	ok, err := f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
		types.AutomationRunFailed, "model unavailable", nil)
	require.ErrorContains(t, err, "forced message completion failure")
	require.False(t, ok)
	var persisted types.AutomationRun
	require.NoError(t, f.db.First(&persisted, "id = ?", run.ID).Error)
	require.Equal(t, types.AutomationRunRunning, persisted.Status)
	message, err := f.messages.GetMessage(f.ctx, run.SessionID, answer.ID)
	require.NoError(t, err)
	require.False(t, message.IsCompleted)
	require.Zero(t, stopped)
	require.Zero(t, streams.mutations())
	require.Zero(t, f.reload(t, a.ID).ConsecutiveFailures)
	require.NoError(t, f.db.Exec(`DROP TRIGGER reject_terminal_message`).Error)
	f.now = run.LeaseUntil.Add(time.Second)
	require.NoError(t, f.svc.expireLeases(context.Background(), f.now))
	require.NoError(t, f.db.First(&persisted, "id = ?", run.ID).Error)
	require.Equal(t, types.AutomationRunNeedsAttention, persisted.Status)
	message, err = f.messages.GetMessage(f.ctx, run.SessionID, answer.ID)
	require.NoError(t, err)
	require.True(t, message.IsCompleted)
	require.NotEmpty(t, message.Content)
	require.Empty(t, f.sessions.calls, "lease recovery finalizes the stored run without executing the engine")
	require.Equal(t, 1, stopped)
}

func TestAutomationMessagePersistenceFailureDoesNotPublishEngineCompletion(t *testing.T) {
	f := newAutomationFixture(t)
	_, run, answer := boundAutomationGuardRun(t, f)
	session, err := f.sessions.GetSession(f.ctx, run.SessionID)
	require.NoError(t, err)
	streams := guardAutomationStreams(f)
	published := 0
	f.svc.Events = func(context.Context, *types.Session, *types.Message, *event.EventBus) func(context.Context) error {
		return func(ctx context.Context) error {
			published++
			return streams.AppendEvent(ctx, run.SessionID, answer.ID, interfaces.StreamEvent{
				ID: "engine-complete", Type: types.ResponseTypeComplete, Done: true,
			})
		}
	}
	require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_normal_persistence BEFORE UPDATE OF is_completed ON messages
		BEGIN SELECT RAISE(FAIL, 'forced normal message persistence failure'); END`).Error)
	out := f.svc.agentQA(f.ctx, &types.QARequest{
		Session: session, AssistantMessageID: answer.ID,
		UserMessageID: run.UserMessageID, Query: "guarded question",
	}, session, answer)
	require.Equal(t, types.AutomationRunFailed, out.status)
	require.Contains(t, out.reason, "forced normal message persistence failure")
	require.Zero(t, published)
	message, err := f.messages.GetMessage(f.ctx, run.SessionID, answer.ID)
	require.NoError(t, err)
	require.False(t, message.IsCompleted)
	events, _, err := streams.GetEvents(f.ctx, run.SessionID, answer.ID, 0)
	require.NoError(t, err)
	for _, event := range events {
		require.NotEqual(t, types.ResponseTypeComplete, event.Type)
	}
	require.Len(t, f.sessions.calls, 1)
}

func TestAutomationLosingTerminalFinalizerDoesNotMutateMessageStreamsOrPause(t *testing.T) {
	for _, loss := range []string{"owner", "status", "message-sql"} {
		t.Run(loss, func(t *testing.T) {
			f := newAutomationFixture(t)
			a, run, answer := boundAutomationGuardRun(t, f)
			streams := guardAutomationStreams(f)
			require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
			stopped := 0
			f.svc.StopDelegation = func(context.Context, uint64, string, string, string) error { stopped++; return nil }
			var noticesBefore int64
			require.NoError(t, f.db.Model(&types.Notification{}).Count(&noticesBefore).Error)
			switch loss {
			case "owner":
				require.NoError(t, f.db.Model(&types.AutomationRun{}).Where("id = ?", run.ID).
					UpdateColumn("owner", "new-owner").Error)
			case "status":
				require.NoError(t, f.db.Model(&types.AutomationRun{}).Where("id = ?", run.ID).
					UpdateColumn("status", types.AutomationRunAwaitingApproval).Error)
			case "message-sql":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_terminal_message
					BEFORE UPDATE OF is_completed ON messages
					BEGIN SELECT RAISE(FAIL, 'forced message completion failure'); END`).Error)
			}
			f.svc.record(f.ctx, run, runOutcome{
				status: types.AutomationRunFailed, reason: "stale completion", pause: "must not pause",
			})
			message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
			require.NoError(t, err)
			require.False(t, message.IsCompleted)
			require.Empty(t, message.Content)
			require.Zero(t, streams.mutations())
			require.Zero(t, stopped)
			require.True(t, f.reload(t, a.ID).Enabled)
			require.Zero(t, f.reload(t, a.ID).ConsecutiveFailures)
			var noticesAfter int64
			require.NoError(t, f.db.Model(&types.Notification{}).Count(&noticesAfter).Error)
			require.Equal(t, noticesBefore, noticesAfter)
		})
	}
}

func TestAutomationTerminalFinalizerUsesDurableBindingInsteadOfStalePointer(t *testing.T) {
	f := newAutomationFixture(t)
	_, run, answer := boundAutomationGuardRun(t, f)
	decoy := &types.Message{SessionID: run.SessionID, RequestID: "different-request", Role: "assistant"}
	decoy, err := f.messages.CreateMessage(f.ctx, decoy)
	require.NoError(t, err)
	streams := guardAutomationStreams(f)
	require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
	stale := *run
	stale.AssistantMessageID = decoy.ID
	ok, err := f.svc.finishRun(context.Background(), &stale, []string{types.AutomationRunRunning},
		types.AutomationRunFailed, "stored terminal reason", nil)
	require.NoError(t, err)
	require.True(t, ok)
	message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
	require.NoError(t, err)
	require.True(t, message.IsCompleted)
	require.Equal(t, "stored terminal reason", message.Content)
	untouched, err := f.messages.GetMessage(f.ctx, decoy.SessionID, decoy.ID)
	require.NoError(t, err)
	require.False(t, untouched.IsCompleted)
	live, _, err := streams.GetLiveRun(f.ctx, run.SessionID)
	require.NoError(t, err)
	require.Empty(t, live)
}

func TestAutomationTerminalMessagePreservesCurrentContentAndMetadata(t *testing.T) {
	for _, state := range []string{"generating", "completed", "completed-empty", "awaiting"} {
		t.Run(state, func(t *testing.T) {
			f := newAutomationFixture(t)
			_, run, answer := boundAutomationGuardRun(t, f)
			answer.Content = strings.Repeat("durable partial ", 400)
			answer.AgentSteps = types.AgentSteps{{Thought: "stored reasoning"}}
			answer.Usage = &types.TokenUsage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}
			answer.RenderedContent = "stored context"
			answer.SandboxCheckpoint = &types.SandboxCheckpoint{
				SandboxID: "sandbox", CommitSHA: "commit", CommittedAt: f.now,
			}
			answer.Artifacts = types.MessageArtifacts{{
				URL: "local://private-artifact", FileName: "kept.txt", CreatedAt: f.now,
			}}
			answer.IsCompleted = strings.HasPrefix(state, "completed")
			if state == "completed-empty" {
				answer.Content = ""
			}
			if state == "awaiting" {
				answer.RunState = types.MessageRunStateAwaitingInput
			}
			require.NoError(t, f.messages.UpdateMessage(f.ctx, answer))
			require.NoError(t, f.messages.repo.UpdateMessageContextCheckpoint(f.ctx, answer.SessionID, answer.ID,
				&types.ContextCheckpoint{Summary: "kept checkpoint"}))
			streams := guardAutomationStreams(f)
			before, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
			require.NoError(t, err)
			_, err = f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
				types.AutomationRunFailed, "must not replace a partial answer", nil)
			require.NoError(t, err)
			after, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
			require.NoError(t, err)
			require.Equal(t, before.Content, after.Content)
			require.Equal(t, state != "awaiting", after.IsCompleted)
			require.Equal(t, before.RunState, after.RunState)
			require.Equal(t, before.AgentSteps, after.AgentSteps)
			require.Equal(t, before.Usage, after.Usage)
			require.Equal(t, before.Artifacts, after.Artifacts)
			require.Equal(t, before.SandboxCheckpoint, after.SandboxCheckpoint)
			require.Equal(t, before.ContextCheckpoint, after.ContextCheckpoint)
			require.Equal(t, before.RenderedContent, after.RenderedContent)
			events, _, err := streams.GetEvents(f.ctx, answer.SessionID, answer.ID, 0)
			require.NoError(t, err)
			data, err := json.Marshal(events)
			require.NoError(t, err)
			require.NotContains(t, string(data), "local://private-artifact")
			if state == "awaiting" {
				require.Zero(t, streams.mutations())
			}
		})
	}
}

func TestAutomationTerminalFinalizerDoesNotTouchForeignMessageBindings(t *testing.T) {
	cases := []string{
		"message-role", "message-request", "message-session", "session-tenant", "session-owner",
		"message-deleted", "session-deleted", "run-tenant",
	}
	for _, mismatch := range cases {
		t.Run(mismatch, func(t *testing.T) {
			f := newAutomationFixture(t)
			_, run, answer := boundAutomationGuardRun(t, f)
			switch mismatch {
			case "message-role":
				require.NoError(t, f.db.Model(&types.Message{}).Where("id = ?", answer.ID).
					UpdateColumn("role", "user").Error)
			case "message-request":
				require.NoError(t, f.db.Model(&types.Message{}).Where("id = ?", answer.ID).
					UpdateColumn("request_id", "different-run").Error)
			case "message-session":
				require.NoError(t, f.db.Model(&types.Message{}).Where("id = ?", answer.ID).
					UpdateColumn("session_id", "different-session").Error)
			case "session-tenant":
				require.NoError(t, f.db.Model(&types.Session{}).Where("id = ?", run.SessionID).
					UpdateColumn("tenant_id", automationTenant+1).Error)
			case "session-owner":
				require.NoError(t, f.db.Model(&types.Session{}).Where("id = ?", run.SessionID).
					UpdateColumn("user_id", "different-owner").Error)
			case "message-deleted":
				require.NoError(t, f.db.Where("id = ?", answer.ID).Delete(&types.Message{}).Error)
			case "session-deleted":
				require.NoError(t, f.db.Where("id = ?", run.SessionID).Delete(&types.Session{}).Error)
			case "run-tenant":
				require.NoError(t, f.db.Model(&types.AutomationRun{}).Where("id = ?", run.ID).
					UpdateColumn("tenant_id", automationTenant+1).Error)
			}
			streams := guardAutomationStreams(f)
			require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
			_, _ = f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
				types.AutomationRunFailed, "must not write here", nil)
			var message types.Message
			require.NoError(t, f.db.Unscoped().First(&message, "id = ?", answer.ID).Error)
			require.False(t, message.IsCompleted)
			require.Empty(t, message.Content)
			require.Zero(t, streams.mutations())
		})
	}
}

func TestAutomationMessageAllocationChecksActualSessionScope(t *testing.T) {
	for _, mismatch := range []string{"tenant", "owner", "deleted"} {
		t.Run(mismatch, func(t *testing.T) {
			f := newAutomationFixture(t)
			a := f.create(t, types.AutomationPatch{})
			run, err := f.svc.RunNow(f.ctx, a.ID)
			require.NoError(t, err)
			claimed, err := f.svc.startRun(f.ctx, run, f.now)
			require.NoError(t, err)
			require.True(t, claimed)
			session, err := f.svc.runSession(f.ctx, a, run)
			require.NoError(t, err)
			switch mismatch {
			case "tenant":
				require.NoError(t, f.db.Model(&types.Session{}).Where("id = ?", session.ID).
					UpdateColumn("tenant_id", automationTenant+1).Error)
			case "owner":
				require.NoError(t, f.db.Model(&types.Session{}).Where("id = ?", session.ID).
					UpdateColumn("user_id", "another-owner").Error)
			case "deleted":
				require.NoError(t, f.db.Where("id = ?", session.ID).Delete(&types.Session{}).Error)
			}
			_, _, err = f.svc.startMessages(f.ctx, run, session, "must not allocate into this session")
			require.Error(t, err)
			var count int64
			require.NoError(t, f.db.Model(&types.Message{}).Where("request_id = ?", run.ID).Count(&count).Error)
			require.Zero(t, count)
			var durable types.AutomationRun
			require.NoError(t, f.db.First(&durable, "id = ?", run.ID).Error)
			require.Empty(t, durable.AssistantMessageID)
		})
	}
}

func TestAutomationTerminalStreamPreservesCurrentResumeSegmentAndExistingCompletion(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(fmt.Sprintf("completed=%t", completed), func(t *testing.T) {
			f := newAutomationFixture(t)
			_, run, answer := boundAutomationGuardRun(t, f)
			answer.Content = "current durable segment"
			answer.IsCompleted = completed
			require.NoError(t, f.messages.UpdateMessage(f.ctx, answer))
			require.NoError(t, f.db.Model(&types.AutomationRun{}).Where("id = ?", run.ID).
				Updates(map[string]any{"resume": true, "pending_prompt_id": "current-prompt"}).Error)
			streams := guardAutomationStreams(f)
			require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
			seed := []interfaces.StreamEvent{
				{
					ID: "query-current", Type: types.ResponseTypeAgentQuery,
					Data: map[string]interface{}{"resume_pending_id": "current-prompt"},
				},
				{ID: "partial-current", Type: types.ResponseTypeAnswer, Content: "current transient output"},
			}
			if completed {
				seed = append(seed, interfaces.StreamEvent{
					ID: "complete-current", Type: types.ResponseTypeComplete,
					Data: map[string]interface{}{"final_content": answer.Content}, Done: true,
				})
			}
			for _, event := range seed {
				require.NoError(t, streams.MemoryStreamManager.AppendEvent(f.ctx, run.SessionID, answer.ID, event))
			}
			ok, err := f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
				types.AutomationRunFailed, "resume failed", nil)
			require.NoError(t, err)
			require.True(t, ok)
			events, _, err := streams.GetEvents(f.ctx, run.SessionID, answer.ID, 0)
			require.NoError(t, err)
			require.Equal(t, "query-current", events[0].ID)
			require.Equal(t, "partial-current", events[1].ID)
			completions := 0
			for _, event := range events {
				if event.Type == types.ResponseTypeComplete {
					completions++
					require.Equal(t, answer.Content, event.Data["final_content"])
				}
			}
			require.Equal(t, 1, completions)
			require.Zero(t, streams.resets)
			if completed {
				require.Zero(t, streams.appends)
			}
		})
	}
}

func TestAutomationAwaitingMessageStillReceivesBrokerClosedSteps(t *testing.T) {
	f := newAutomationFixture(t)
	f.svc.runs = NewSuspendedRunService(f.broker, f.messages.repo)
	f.suspendOnApproval(t, "op:guard")
	a := f.create(t, types.AutomationPatch{})
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	run := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunAwaitingApproval, run.Status)
	state, err := f.broker.Suspensions().Get(f.ctx, run.AssistantMessageID)
	require.NoError(t, err)
	require.NotNil(t, state)
	state.Snapshot, err = json.Marshal(agent.RunSnapshot{
		Version: agent.RunSnapshotVersion, Query: "guarded question",
		CompletedSteps: []types.AgentStep{{Thought: "earlier round"}},
		PendingRound: agent.PendingRound{
			Step:  types.AgentStep{Thought: "waiting for approval"},
			Calls: []agent.PendingCall{{ID: "blocked-call", Name: "guarded_tool", Arguments: `{}`}},
		},
	})
	require.NoError(t, err)
	require.NoError(t, f.broker.Suspensions().Save(f.ctx, state))
	ok, err := f.svc.finishRun(context.Background(), &run, []string{types.AutomationRunAwaitingApproval},
		types.AutomationRunFailed, "approval ended", nil)
	require.NoError(t, err)
	require.True(t, ok)
	waiting, err := f.messages.GetMessage(f.ctx, run.SessionID, run.AssistantMessageID)
	require.NoError(t, err)
	require.False(t, waiting.IsCompleted)
	require.Equal(t, types.MessageRunStateAwaitingInput, waiting.RunState)
	f.svc.closePrompt(f.ctx, run.PendingPromptID, types.AgentPromptFailed, "approval ended")
	closed, err := f.messages.GetMessage(f.ctx, run.SessionID, run.AssistantMessageID)
	require.NoError(t, err)
	require.True(t, closed.IsCompleted)
	require.Empty(t, closed.RunState)
	require.GreaterOrEqual(t, len(closed.AgentSteps), 2)
	last := closed.AgentSteps[len(closed.AgentSteps)-1]
	require.NotEmpty(t, last.ToolCalls)
	require.NotNil(t, last.ToolCalls[0].Result)
	require.False(t, last.ToolCalls[0].Result.Success)
}

func approvedAutomationPendingRound(t *testing.T) (
	*automationFixture, *SuspendedRunService, *types.AutomationRun, *types.Message,
) {
	t.Helper()
	f, models := newAutomationRealMessageFixture(t)
	runs := NewSuspendedRunService(f.broker, f.messages.repo)
	runs.RecoverAnswered = f.svc.RecoverAnswered
	f.svc.runs = runs
	f.suspendOnApproval(t, "op:guard")
	a := f.create(t, types.AutomationPatch{ModelID: ptr("one")})
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	run := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunAwaitingApproval, run.Status)
	state, err := f.broker.Suspensions().Get(f.ctx, run.AssistantMessageID)
	require.NoError(t, err)
	require.NotNil(t, state)
	request, err := json.Marshal(types.ResumableAgentRequest{SummaryModelID: "one"})
	require.NoError(t, err)
	snap := agent.RunSnapshot{
		Version: agent.RunSnapshotVersion, Query: "guarded question", Request: request,
		CompletedSteps: []types.AgentStep{{Thought: "earlier round"}},
		KnowledgeRefs:  []*types.SearchResult{{ID: "snapshot-ref", KnowledgeID: "snapshot-document"}},
		PendingRound: agent.PendingRound{
			Step: types.AgentStep{Thought: "waiting for approval", ToolCalls: []types.ToolCall{
				{ID: "finished-call", Name: "first_tool", Result: &types.ToolResult{Success: true, Output: "done"}},
			}},
			Calls: []agent.PendingCall{
				{ID: "finished-call", Name: "first_tool", Arguments: `{}`},
				{ID: "blocked-call", Name: "guarded_tool", Arguments: `{}`},
			},
			BlockedIndex: 1,
		},
	}
	state.Snapshot, err = json.Marshal(snap)
	require.NoError(t, err)
	require.NoError(t, f.broker.Suspensions().Save(f.ctx, state))
	waiting := readAutomationAnswer(t, f, run)
	waiting.AgentSteps = snap.DisplaySteps()
	waiting.Content = "durable partial answer"
	waiting.Usage = &types.TokenUsage{PromptTokens: 5, CompletionTokens: 3, TotalTokens: 8}
	waiting.RenderedContent = "stored context"
	waiting.Artifacts = types.MessageArtifacts{{URL: "local://kept-artifact", FileName: "kept.txt", CreatedAt: f.now}}
	waiting.SandboxCheckpoint = &types.SandboxCheckpoint{SandboxID: "kept-sandbox", CommitSHA: "kept-commit"}
	require.NoError(t, f.svc.messages.UpdateMessage(f.ctx, waiting))
	require.NoError(t, f.messages.repo.UpdateMessageContextCheckpoint(f.ctx, waiting.SessionID, waiting.ID,
		&types.ContextCheckpoint{Summary: "kept checkpoint"}))
	deleteAutomationModel(t, f, models, "one")
	ok, err := f.broker.Store().Transition(f.ctx, run.PendingPromptID, types.AgentPromptTransition{
		From: []string{types.AgentPromptSuspended}, To: types.AgentPromptAnswered,
		Response: types.JSON(`{"approved":true}`),
	})
	require.NoError(t, err)
	require.True(t, ok)
	prompt, err := f.broker.Store().Get(f.ctx, run.PendingPromptID)
	require.NoError(t, err)
	handled, err := runs.RecoverAnswered(f.ctx, prompt)
	require.NoError(t, err)
	require.True(t, handled)
	require.NoError(t, f.db.First(&run, "id = ?", run.ID).Error)
	return f, runs, &run, readAutomationAnswer(t, f, run)
}

func TestAutomationApprovedResumeValidationFailurePreservesBrokerClosure(t *testing.T) {
	for _, scenario := range []string{"snapshot-refs", "existing-refs"} {
		t.Run(scenario, func(t *testing.T) {
			f, runs, run, before := approvedAutomationPendingRound(t)
			if scenario == "existing-refs" {
				before.KnowledgeReferences = types.References{{ID: "stored-ref", KnowledgeID: "stored-document"}}
				require.NoError(t, f.svc.messages.UpdateMessage(f.ctx, before))
			}
			*run = f.settleRun(t, run.ID)
			require.Equal(t, types.AutomationRunFailed, run.Status)
			waiting := readAutomationAnswer(t, f, *run)
			require.False(t, waiting.IsCompleted, "broker owns the pending round until closure")
			require.Equal(t, types.MessageRunStateAwaitingInput, waiting.RunState)
			past := time.Now().Add(-time.Hour)
			ok, err := f.broker.Store().Transition(f.ctx, run.PendingPromptID, types.AgentPromptTransition{
				From: []string{types.AgentPromptAnswered}, To: types.AgentPromptAnswered, LeaseUntil: &past,
			})
			require.NoError(t, err)
			require.True(t, ok)
			n, err := runs.Reap(f.ctx, time.Now().UTC())
			require.NoError(t, err)
			require.Equal(t, 1, n)
			closed := readAutomationAnswer(t, f, *run)
			require.True(t, closed.IsCompleted)
			require.Empty(t, closed.RunState)
			require.Len(t, closed.AgentSteps, 2)
			require.Len(t, closed.AgentSteps[1].ToolCalls, 2, "Reap must durably close the blocked call")
			blocked := closed.AgentSteps[1].ToolCalls[1]
			require.Equal(t, "blocked-call", blocked.ID)
			require.NotNil(t, blocked.Result)
			require.False(t, blocked.Result.Success)
			require.NotEmpty(t, blocked.Result.Error)
			require.Equal(t, before.AgentSteps[0], closed.AgentSteps[0])
			require.Equal(t, before.AgentSteps[1].ToolCalls[0], closed.AgentSteps[1].ToolCalls[0])
			if scenario == "existing-refs" {
				require.Equal(t, before.KnowledgeReferences, closed.KnowledgeReferences)
			} else {
				require.Len(t, closed.KnowledgeReferences, 1)
				require.Equal(t, "snapshot-ref", closed.KnowledgeReferences[0].ID)
			}
			require.Equal(t, before.Content, closed.Content)
			require.Equal(t, before.Usage, closed.Usage)
			require.Equal(t, before.Artifacts, closed.Artifacts)
			require.Equal(t, before.RenderedContent, closed.RenderedContent)
			require.Equal(t, before.SandboxCheckpoint, closed.SandboxCheckpoint)
			require.Equal(t, before.ContextCheckpoint, closed.ContextCheckpoint)
			require.Len(t, f.sessions.calls, 1, "validation failure and approval cleanup must not replay AgentQA")
			prompt, err := f.broker.Store().Get(f.ctx, run.PendingPromptID)
			require.NoError(t, err)
			require.Equal(t, types.AgentPromptFailed, prompt.Status)
			saved, err := f.broker.Suspensions().Get(f.ctx, run.AssistantMessageID)
			require.NoError(t, err)
			require.Nil(t, saved)
		})
	}
}

func automationPostgresGuardFixture(t *testing.T) (*automationFixture, string) {
	t.Helper()
	dsn := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_REPOSITORY_TEST_POSTGRES_DSN for automation transaction guards")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	adminSQL, err := admin.DB()
	require.NoError(t, err)
	schema := "automation_terminal_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
		require.NoError(t, adminSQL.Close())
	})
	separator := " "
	if strings.Contains(dsn, "://") {
		separator = "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
	}
	scopedDSN := dsn + separator + "search_path=" + schema
	db, err := gorm.Open(postgres.Open(scopedDSN), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	return newAutomationFixtureDB(t, db), scopedDSN
}

func TestAutomationPostgresTerminalCASAndCurrentContent(t *testing.T) {
	t.Run("one-finalizer", func(t *testing.T) {
		f, _ := automationPostgresGuardFixture(t)
		_, run, answer := boundAutomationGuardRun(t, f)
		streams := guardAutomationStreams(f)
		require.NoError(t, streams.SetLiveRun(f.ctx, run.SessionID, answer.ID, run.ID))
		start := make(chan struct{})
		winners := make(chan bool, 2)
		failures := make(chan error, 2)
		var workers sync.WaitGroup
		for _, reason := range []string{"first terminal reason", "second terminal reason"} {
			workers.Add(1)
			go func(reason string) {
				defer workers.Done()
				candidate := *run
				<-start
				won, err := f.svc.finishRun(context.Background(), &candidate, []string{types.AutomationRunRunning},
					types.AutomationRunFailed, reason, nil)
				winners <- won
				failures <- err
			}(reason)
		}
		close(start)
		workers.Wait()
		close(winners)
		close(failures)
		count := 0
		for won := range winners {
			if won {
				count++
			}
		}
		for err := range failures {
			require.NoError(t, err)
		}
		require.Equal(t, 1, count)
		var durable types.AutomationRun
		require.NoError(t, f.db.First(&durable, "id = ?", run.ID).Error)
		message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
		require.NoError(t, err)
		require.True(t, message.IsCompleted)
		require.Equal(t, durable.Error, message.Content)
		require.Equal(t, 1, streams.appends)
	})
	t.Run("partial-after-read", func(t *testing.T) {
		f, dsn := automationPostgresGuardFixture(t)
		_, run, answer := boundAutomationGuardRun(t, f)
		peer, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
		require.NoError(t, err)
		peerSQL, err := peer.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, peerSQL.Close()) })
		var once sync.Once
		var peerErr error
		beforeMessageUpdate := func(tx *gorm.DB) {
			if tx.Statement.Schema != nil && tx.Statement.Schema.Table == "messages" {
				once.Do(func() {
					peerErr = peer.Model(&types.Message{}).Where("id = ?", answer.ID).
						UpdateColumn("content", "partial saved after terminal read").Error
				})
			}
		}
		callbacks := f.db.Callback().Update().Before("gorm:update")
		require.NoError(t, callbacks.Register("guard:concurrent_partial", beforeMessageUpdate))
		ok, err := f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
			types.AutomationRunFailed, "must not replace concurrent partial", nil)
		require.NoError(t, err)
		require.NoError(t, peerErr)
		require.True(t, ok)
		message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
		require.NoError(t, err)
		require.True(t, message.IsCompleted)
		require.Equal(t, "partial saved after terminal read", message.Content)
	})
}

func TestAutomationPostgresMessageWriteFailuresRollBack(t *testing.T) {
	for _, stage := range []string{"terminal", "assistant-insert", "binding"} {
		t.Run(stage, func(t *testing.T) {
			f, _ := automationPostgresGuardFixture(t)
			var run *types.AutomationRun
			var answer *types.Message
			var session *types.Session
			if stage == "terminal" {
				_, run, answer = boundAutomationGuardRun(t, f)
			} else {
				a := f.create(t, types.AutomationPatch{})
				var err error
				run, err = f.svc.RunNow(f.ctx, a.ID)
				require.NoError(t, err)
				claimed, err := f.svc.startRun(f.ctx, run, f.now)
				require.NoError(t, err)
				require.True(t, claimed)
				session, err = f.svc.runSession(f.ctx, a, run)
				require.NoError(t, err)
			}
			require.NoError(t, f.db.Exec(`CREATE FUNCTION reject_automation_message() RETURNS trigger
				LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced automation write failure'; END; $$`).Error)
			switch stage {
			case "terminal":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_lifecycle BEFORE UPDATE OF is_completed
					ON messages FOR EACH ROW EXECUTE FUNCTION reject_automation_message()`).Error)
				ok, err := f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
					types.AutomationRunFailed, "terminal failure", nil)
				require.ErrorContains(t, err, "forced automation write failure")
				require.False(t, ok)
				var durable types.AutomationRun
				require.NoError(t, f.db.First(&durable, "id = ?", run.ID).Error)
				require.Equal(t, types.AutomationRunRunning, durable.Status)
				message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
				require.NoError(t, err)
				require.False(t, message.IsCompleted)
				require.NoError(t, f.db.Exec(`DROP TRIGGER reject_lifecycle ON messages`).Error)
				ok, err = f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
					types.AutomationRunFailed, "terminal retry", nil)
				require.NoError(t, err)
				require.True(t, ok)
				require.Empty(t, f.sessions.calls)
				return
			case "assistant-insert":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_lifecycle BEFORE INSERT ON messages
					FOR EACH ROW WHEN (NEW.role = 'assistant') EXECUTE FUNCTION reject_automation_message()`).Error)
			case "binding":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_lifecycle BEFORE UPDATE OF assistant_message_id
					ON automation_runs FOR EACH ROW WHEN (NEW.assistant_message_id <> '')
					EXECUTE FUNCTION reject_automation_message()`).Error)
			}
			_, _, err := f.svc.startMessages(f.ctx, run, session, "must roll back")
			require.ErrorContains(t, err, "forced automation write failure")
			var count int64
			require.NoError(t, f.db.Model(&types.Message{}).Where("request_id = ?", run.ID).Count(&count).Error)
			require.Zero(t, count)
			var durable types.AutomationRun
			require.NoError(t, f.db.First(&durable, "id = ?", run.ID).Error)
			require.Empty(t, durable.AssistantMessageID)
		})
	}
}

func TestAutomationMessageAllocationRollsBackAndRejectsStaleOrRepeatOwners(t *testing.T) {
	for _, failure := range []string{"assistant-insert", "binding-update", "stale-owner", "repeat"} {
		t.Run(failure, func(t *testing.T) {
			f := newAutomationFixture(t)
			a := f.create(t, types.AutomationPatch{})
			run, err := f.svc.RunNow(f.ctx, a.ID)
			require.NoError(t, err)
			claimed, err := f.svc.startRun(f.ctx, run, f.now)
			require.NoError(t, err)
			require.True(t, claimed)
			session, err := f.svc.runSession(f.ctx, a, run)
			require.NoError(t, err)
			count := int64(0)
			switch failure {
			case "repeat":
				_, _, err := f.svc.startMessages(f.ctx, run, session, "first allocation")
				require.NoError(t, err)
				count = 2
			case "assistant-insert":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_assistant BEFORE INSERT ON messages
					WHEN NEW.role = 'assistant' BEGIN SELECT RAISE(FAIL, 'forced assistant failure'); END`).Error)
			case "binding-update":
				require.NoError(t, f.db.Exec(`CREATE TRIGGER reject_binding
					BEFORE UPDATE OF assistant_message_id ON automation_runs
					WHEN NEW.assistant_message_id <> '' BEGIN SELECT RAISE(FAIL, 'forced binding failure'); END`).Error)
			default:
				require.NoError(t, f.db.Model(&types.AutomationRun{}).Where("id = ?", run.ID).
					UpdateColumn("owner", "another-instance").Error)
			}
			before := *run
			_, _, err = f.svc.startMessages(f.ctx, run, session, "must not allocate")
			require.Error(t, err)
			var messages int64
			require.NoError(t, f.db.Model(&types.Message{}).Where("request_id = ?", run.ID).Count(&messages).Error)
			require.Equal(t, count, messages)
			require.Equal(t, before.SessionID, run.SessionID)
			require.Equal(t, before.UserMessageID, run.UserMessageID)
			require.Equal(t, before.AssistantMessageID, run.AssistantMessageID)
			if failure == "assistant-insert" || failure == "binding-update" {
				trigger := "reject_assistant"
				if failure == "binding-update" {
					trigger = "reject_binding"
				}
				require.NoError(t, f.db.Exec("DROP TRIGGER "+trigger).Error)
				_, answer, err := f.svc.startMessages(f.ctx, run, session, "retry allocation")
				require.NoError(t, err)
				require.Equal(t, answer.ID, run.AssistantMessageID)
				require.NoError(t, f.db.Model(&types.Message{}).Where("request_id = ?", run.ID).Count(&messages).Error)
				require.EqualValues(t, 2, messages)
			}
		})
	}
}

func TestAutomationTerminalCompletionDoesNotClearAnotherAssistantHandoff(t *testing.T) {
	f := newAutomationFixture(t)
	_, run, answer := boundAutomationGuardRun(t, f)
	streams := guardAutomationStreams(f)
	require.NoError(t, streams.ClaimLiveRun(f.ctx, run.SessionID, "next-assistant", "next-request"))
	ok, err := f.svc.finishRun(context.Background(), run, []string{types.AutomationRunRunning},
		types.AutomationRunFailed, "old run ended", nil)
	require.NoError(t, err)
	require.True(t, ok)
	message, err := f.messages.GetMessage(f.ctx, answer.SessionID, answer.ID)
	require.NoError(t, err)
	require.True(t, message.IsCompleted)
	assistant, request, err := streams.GetLiveRun(f.ctx, run.SessionID)
	require.NoError(t, err)
	require.Equal(t, "next-assistant", assistant)
	require.Equal(t, "next-request", request)
}

func TestAutomationCancellationWinsApprovalRace(t *testing.T) {
	f := newAutomationFixture(t)
	a := f.create(t, types.AutomationPatch{})
	f.suspendOnApproval(t, "op:x")
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	r := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunAwaitingApproval, r.Status)
	// A remote cancellation can land after execute checked its context but
	// before it records the approval suspension. Do not resume that run.
	require.NoError(t, f.db.Model(r).Update("cancel_requested", true).Error)
	ok, err := f.broker.Store().Transition(f.ctx, r.PendingPromptID, types.AgentPromptTransition{
		From:     []string{types.AgentPromptSuspended},
		To:       types.AgentPromptAnswered,
		Response: types.JSON(`{"approved":true}`),
	})
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, f.svc.queueResume(f.ctx, r.ID, r.PendingPromptID))
	require.NoError(t, f.svc.reconcileAwaiting(f.ctx, f.now))
	require.NoError(t, f.db.First(&r, "id = ?", r.ID).Error)
	require.Equal(t, types.AutomationRunCancelled, r.Status)
}
