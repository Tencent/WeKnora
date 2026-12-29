package service

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/Tencent/WeKnora/internal/types"
)

// utc8 and utcMinus5 stand in for scheduler processes whose local clock has a
// positive (e.g. TZ=Asia/Shanghai) or negative (e.g. TZ=America/New_York) UTC
// offset.
var (
	utc8      = time.FixedZone("UTC+08", 8*3600)
	utcMinus5 = time.FixedZone("UTC-05", -5*3600)
)

func onceTrigger(at time.Time) *types.AutomationTrigger {
	return &types.AutomationTrigger{Type: types.AutomationTriggerOnce, At: at.Format(time.RFC3339), Timezone: "UTC"}
}

// The scheduler clock shows a +08:00 wall time while next_run_at is stored
// as UTC. One second before the real due instant, the raw text comparison
// next_run_at <= now still matches, so the task must not be claimed.
func TestAutomationTickDoesNotClaimFutureTaskInNonUTCClock(t *testing.T) {
	f := newAutomationFixture(t)
	due := f.now.Add(time.Hour)
	a := f.create(t, types.AutomationPatch{Trigger: onceTrigger(due)})
	require.Equal(t, due, a.NextRunAt.UTC())

	f.now = due.Add(-time.Second).In(utc8)
	f.svc.tick(context.Background())

	require.Empty(t, f.runs(t, a.ID))
	reloaded := f.reload(t, a.ID)
	require.True(t, reloaded.Enabled)
	require.NotNil(t, reloaded.NextRunAt)
	require.Equal(t, due, reloaded.NextRunAt.UTC())
	require.Equal(t, int64(0), reloaded.Version)
	select {
	case <-f.svc.wake:
		t.Fatal("a future task woke the scheduler")
	default:
	}
}

// claim must refuse a due time in the future even when the query let it
// through, whatever offset the caller's clock carried.
func TestAutomationClaimRejectsFutureDueAt(t *testing.T) {
	f := newAutomationFixture(t)
	due := f.now.Add(time.Minute)
	a := f.create(t, types.AutomationPatch{Trigger: onceTrigger(due)})

	require.NoError(t, f.svc.claimDue(context.Background(), due.Add(-59*time.Second).In(utc8)))

	require.Empty(t, f.runs(t, a.ID))
	require.Equal(t, int64(0), f.reload(t, a.ID).Version)
}

// A unique slot (automation, scheduled_at, trigger_kind) that already holds
// a run must not be reported as a fresh queued run: no wake, no extra rows,
// however often the claim replays.
func TestAutomationDuplicateSlotDoesNotWake(t *testing.T) {
	f := newAutomationFixture(t)
	due := f.now.Add(time.Minute)
	a := f.create(t, types.AutomationPatch{Trigger: onceTrigger(due)})

	f.now = due.Add(time.Second)
	require.NoError(t, f.svc.claim(context.Background(), f.reload(t, a.ID), f.now))
	require.Len(t, f.runs(t, a.ID), 1)
	select {
	case <-f.svc.wake:
	default:
		t.Fatal("expected a wake for the first queued run")
	}

	// The executor finished; the slot stays taken for this scheduled_at.
	require.NoError(t, f.db.Model(&types.AutomationRun{}).
		Where("automation_id = ?", a.ID).
		Update("status", types.AutomationRunSucceeded).Error)

	// Pretend the same slot comes due again with no new schedule behind it.
	wakes := 0
	for i := 0; i < 32; i++ {
		require.NoError(t, f.db.Model(&types.Automation{}).Where("id = ?", a.ID).
			Updates(map[string]any{"next_run_at": due, "enabled": true, "version": 0}).Error)
		var stale types.Automation
		require.NoError(t, f.db.Where("id = ?", a.ID).First(&stale).Error)
		require.NoError(t, f.svc.claim(context.Background(), &stale, f.now))
		select {
		case <-f.svc.wake:
			wakes++
		default:
		}
	}
	require.Zero(t, wakes)
	require.Len(t, f.runs(t, a.ID), 1)
}

// A due task still claims exactly once, and a once trigger then stops.
func TestAutomationDueTaskStillClaimsUnderUTCClock(t *testing.T) {
	f := newAutomationFixture(t)
	due := f.now.Add(time.Minute)
	a := f.create(t, types.AutomationPatch{Trigger: onceTrigger(due)})

	f.now = due.Add(time.Second)
	f.svc.tick(context.Background())

	runs := f.runs(t, a.ID)
	require.Len(t, runs, 1)
	// tick starts an asynchronous executor. Wait for it to release its slot
	// before the fixture closes SQLite and removes its WAL directory.
	done := f.settleRun(t, runs[0].ID)
	require.Equal(t, types.AutomationRunSucceeded, done.Status)
	reloaded := f.reload(t, a.ID)
	require.False(t, reloaded.Enabled)
	require.Nil(t, reloaded.NextRunAt)
	// Claiming advances the schedule; starting the queued run acquires a second version.
	require.Equal(t, int64(2), reloaded.Version)
}

func rawRunTimeColumn(t *testing.T, f *automationFixture, runID, column string) string {
	t.Helper()
	var raw string
	err := f.db.Raw("SELECT CAST("+column+" AS TEXT) FROM automation_runs WHERE id = ?", runID).Scan(&raw).Error
	require.NoError(t, err)
	return raw
}

func bindSyncedClock(f *automationFixture, initial time.Time) (get func() time.Time, set func(time.Time)) {
	var mu sync.Mutex
	cur := initial
	get = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return cur
	}
	set = func(t time.Time) {
		mu.Lock()
		cur = t
		mu.Unlock()
	}
	f.svc.now = get
	return get, set
}

// Under a negative-offset local clock (e.g. UTC-05), a healthy run that lives
// past its first heartbeat must keep a UTC lease_until in SQLite so the
// scheduler's UTC lease_until < now comparison never kills it prematurely.
func TestAutomationHeartbeatDoesNotExpireHealthyRunUnderNegativeOffsetClock(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.svc.Configure(AutomationConfig{Lease: 2 * time.Second})
	base := f.now.In(utcMinus5)
	_, setNow := bindSyncedClock(f, base)

	started := make(chan struct{})
	release := make(chan struct{})
	f.sessions.run = func(ctx context.Context, _ *types.QARequest, bus *event.EventBus) error {
		close(started)
		select {
		case <-release:
			return complete(ctx, bus, event.AgentCompleteData{FinalAnswer: "done"})
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	a := f.create(t, types.AutomationPatch{})
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	f.svc.tick(context.Background())

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("automation run did not start")
	}
	var running types.AutomationRun
	require.NoError(t, f.db.First(&running, "id = ?", queued.ID).Error)
	require.NotNil(t, running.LeaseUntil)
	initialLease := *running.LeaseUntil

	// Advance clock by 1s in UTC-05 and wait for the real heartbeat to renew.
	setNow(base.Add(time.Second))
	require.Eventually(t, func() bool {
		var row types.AutomationRun
		if err := f.db.First(&row, "id = ?", queued.ID).Error; err != nil || row.LeaseUntil == nil {
			return false
		}
		return row.LeaseUntil.After(initialLease)
	}, 5*time.Second, 25*time.Millisecond)

	rawLease := rawRunTimeColumn(t, f, queued.ID, "lease_until")
	require.Truef(t, strings.HasSuffix(rawLease, "+00:00"), "expected UTC lease_until in SQLite, got %q", rawLease)

	// Scheduler tick must not expire the healthy run after its heartbeat.
	f.svc.tick(context.Background())
	require.NoError(t, f.db.First(&running, "id = ?", queued.ID).Error)
	require.Equal(t, types.AutomationRunRunning, running.Status)
	require.Zero(t, f.reload(t, a.ID).ConsecutiveFailures)

	close(release)
	done := f.settleRun(t, queued.ID)
	require.Equal(t, types.AutomationRunSucceeded, done.Status)
	require.Equal(t, "done", done.Answer)
	rawFinished := rawRunTimeColumn(t, f, queued.ID, "finished_at")
	require.Truef(t, strings.HasSuffix(rawFinished, "+00:00"),
		"expected UTC finished_at in SQLite, got %q", rawFinished)
	reloaded := f.reload(t, a.ID)
	require.True(t, reloaded.Enabled)
	require.Zero(t, reloaded.ConsecutiveFailures)
}

// Under a positive-offset local clock (e.g. UTC+08), if the executor dies
// after renewing its heartbeat, the lease must expire right after Lease rather
// than staying locked for 8 hours due to a +08:00 text timestamp in SQLite.
func TestAutomationHeartbeatLeaseExpiresPromptlyUnderPositiveOffsetClock(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	f.svc.Configure(AutomationConfig{Lease: 2 * time.Second})
	base := f.now.In(utc8)
	getNow, setNow := bindSyncedClock(f, base)

	a := f.create(t, types.AutomationPatch{})
	queued, err := f.svc.RunNow(f.ctx, a.ID)
	require.NoError(t, err)
	started, err := f.svc.startRun(context.Background(), queued, getNow())
	require.NoError(t, err)
	require.True(t, started)
	require.NotNil(t, queued.LeaseUntil)
	initialLease := *queued.LeaseUntil

	hbCtx, hbCancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		f.svc.heartbeat(hbCtx, queued.ID, hbCancel)
	}()

	setNow(base.Add(time.Second))
	require.Eventually(t, func() bool {
		var row types.AutomationRun
		if err := f.db.First(&row, "id = ?", queued.ID).Error; err != nil || row.LeaseUntil == nil {
			return false
		}
		return row.LeaseUntil.After(initialLease)
	}, 5*time.Second, 25*time.Millisecond)

	// Stop the heartbeat without finishing the run to simulate a process crash.
	hbCancel()
	wg.Wait()

	rawLease := rawRunTimeColumn(t, f, queued.ID, "lease_until")
	require.Truef(t, strings.HasSuffix(rawLease, "+00:00"), "expected UTC lease_until in SQLite, got %q", rawLease)

	// Just past Lease (3s after renewal, far less than 8h), tick must reap it.
	setNow(base.Add(4 * time.Second))
	f.svc.tick(context.Background())

	var row types.AutomationRun
	require.NoError(t, f.db.First(&row, "id = ?", queued.ID).Error)
	require.Equal(t, types.AutomationRunNeedsAttention, row.Status)
	require.Equal(t, 1, f.reload(t, a.ID).ConsecutiveFailures)
}

// Even if a pre-existing SQLite row carries a negative-offset lease_until that
// sorts before UTC now in text order, expireLeases must honor the real instant
// and only reap the run once the lease has actually elapsed.
func TestAutomationExpireLeasesHonorsRealInstantForZonedRow(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	a := f.create(t, types.AutomationPatch{})
	zonedLease := f.now.Add(2 * time.Minute).In(utcMinus5)
	run := &types.AutomationRun{
		AutomationID: a.ID, TenantID: automationTenant,
		ScheduledAt: f.now.UTC(), TriggerKind: types.AutomationRunSchedule,
		Status: types.AutomationRunRunning, Owner: "other-instance", LeaseUntil: &zonedLease,
	}
	require.NoError(t, f.db.Create(run).Error)
	rawLease := rawRunTimeColumn(t, f, run.ID, "lease_until")
	require.Truef(t, strings.HasSuffix(rawLease, "-05:00"),
		"test requires a negative-offset SQLite lease_until, got %q", rawLease)

	// Before real expiry: SQLite text comparison matches, but the lease is live.
	f.now = f.now.Add(30 * time.Second).In(utcMinus5)
	f.svc.tick(context.Background())
	require.NoError(t, f.svc.expireLeases(context.Background(), f.now.In(utc8)))
	var current types.AutomationRun
	require.NoError(t, f.db.First(&current, "id = ?", run.ID).Error)
	require.Equal(t, types.AutomationRunRunning, current.Status)

	// After real expiry: tick reaps the abandoned run.
	f.now = f.now.Add(3 * time.Minute).In(utcMinus5)
	f.svc.tick(context.Background())
	require.NoError(t, f.db.First(&current, "id = ?", run.ID).Error)
	require.Equal(t, types.AutomationRunNeedsAttention, current.Status)

	// Calling expireLeases directly with a negative-offset clock on an expired
	// UTC lease must still normalize now to UTC so SQLite matches lease_until < now.
	expiredUTC := f.now.UTC().Add(-time.Minute)
	utcRun := &types.AutomationRun{
		AutomationID: a.ID, TenantID: automationTenant,
		ScheduledAt: f.now.UTC().Add(-2 * time.Minute), TriggerKind: types.AutomationRunSchedule,
		Status: types.AutomationRunRunning, Owner: "other-instance", LeaseUntil: &expiredUTC,
	}
	require.NoError(t, f.db.Create(utcRun).Error)
	require.NoError(t, f.svc.expireLeases(context.Background(), f.now.In(utcMinus5)))
	var utcCurrent types.AutomationRun
	require.NoError(t, f.db.First(&utcCurrent, "id = ?", utcRun.ID).Error)
	require.Equal(t, types.AutomationRunNeedsAttention, utcCurrent.Status)
}

// Expiring a crashed run from the scheduler's background context (which carries
// no TenantIDContextKey) must still close its abandoned assistant message and
// clear the live stream through the real MessageService without panicking.
func TestAutomationExpireLeasesClosesAbandonedMessageWithoutTenantContext(t *testing.T) {
	t.Parallel()
	f := newAutomationFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.Message{}, &types.MessageArtifactRecord{}))
	streams := stream.NewMemoryStreamManager()
	f.svc.messages = NewMessageService(
		repository.NewMessageRepository(f.db), repository.NewSessionRepository(f.db),
		nil, nil, nil, nil, nil, nil,
	)
	f.svc.streams = streams

	a := f.create(t, types.AutomationPatch{})
	session := &types.Session{
		ID: "sess-abandoned", TenantID: automationTenant, UserID: "u",
		Kind: types.SessionKindAutomation, Title: "daily",
	}
	require.NoError(t, f.db.Create(session).Error)
	msg := &types.Message{
		ID: "msg-abandoned", SessionID: session.ID, RequestID: "run-abandoned",
		Role: "assistant", IsCompleted: false, CreatedAt: f.now.UTC(), UpdatedAt: f.now.UTC(),
	}
	require.NoError(t, f.db.Create(msg).Error)
	require.NoError(t, streams.SetLiveRun(context.Background(), session.ID, msg.ID, "run-abandoned"))

	expired := f.now.UTC().Add(-time.Minute)
	run := &types.AutomationRun{
		ID: "run-abandoned", AutomationID: a.ID, TenantID: automationTenant,
		ScheduledAt: f.now.UTC().Add(-2 * time.Minute), TriggerKind: types.AutomationRunSchedule,
		Status: types.AutomationRunRunning, Owner: "dead-instance", LeaseUntil: &expired,
		SessionID: session.ID, AssistantMessageID: msg.ID,
	}
	require.NoError(t, f.db.Create(run).Error)

	f.now = f.now.In(utc8)
	f.svc.tick(context.Background())

	var updatedRun types.AutomationRun
	require.NoError(t, f.db.First(&updatedRun, "id = ?", run.ID).Error)
	require.Equal(t, types.AutomationRunNeedsAttention, updatedRun.Status)

	var updatedMsg types.Message
	require.NoError(t, f.db.First(&updatedMsg, "id = ?", msg.ID).Error)
	require.True(t, updatedMsg.IsCompleted)
	require.Equal(t, "The run was interrupted.", updatedMsg.Content)

	liveMsgID, _, err := streams.GetLiveRun(context.Background(), session.ID)
	require.NoError(t, err)
	require.Empty(t, liveMsgID)
}
