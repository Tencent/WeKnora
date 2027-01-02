package sandbox

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeReaperClient struct {
	summaries []RemoteSandboxSummary
	states    []RemoteSandboxState
	deleted   []string
}

func (f *fakeReaperClient) List(
	_ context.Context, filter RemoteListFilter,
) ([]RemoteSandboxSummary, error) {
	f.states = filter.States
	return f.summaries, nil
}

func (f *fakeReaperClient) Delete(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}

// Paused sandboxes are the whole point: onTimeout=pause means the provider TTL
// never reclaims them, so a sweep that only looked at running ones would miss
// every leaked instance.
func TestReapOrphanSandboxesDeletesUnboundIncludingPaused(t *testing.T) {
	now := time.Now()
	client := &fakeReaperClient{summaries: []RemoteSandboxSummary{
		{ID: "sbx-bound", State: RemoteStateRunning, StartedAt: now.Add(-2 * time.Hour)},
		{ID: "sbx-orphan-running", State: RemoteStateRunning, StartedAt: now.Add(-2 * time.Hour)},
		{ID: "sbx-orphan-paused", State: RemoteStatePaused, StartedAt: now.Add(-2 * time.Hour)},
		// Inside the grace window: may still be mid-creation and unbound.
		{ID: "sbx-fresh", State: RemoteStateRunning, StartedAt: now.Add(-1 * time.Minute)},
	}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		BoundIDs: map[string]struct{}{"sbx-bound": {}},
		TenantID: 7,
		Grace:    30 * time.Minute,
		Now:      func() time.Time { return now },
	})

	require.NoError(t, err)
	require.Equal(t, 2, deleted)
	require.ElementsMatch(t,
		[]string{"sbx-orphan-running", "sbx-orphan-paused"}, client.deleted)
	require.Contains(t, client.states, RemoteStatePaused,
		"the listing filter must include paused sandboxes")
}

func TestReapOrphanSandboxesKeepsBoundSandboxes(t *testing.T) {
	now := time.Now()
	client := &fakeReaperClient{summaries: []RemoteSandboxSummary{
		{ID: "sbx-a", State: RemoteStatePaused, StartedAt: now.Add(-5 * time.Hour)},
	}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		BoundIDs: map[string]struct{}{"sbx-a": {}},
		TenantID: 7,
		Grace:    time.Minute,
		Now:      func() time.Time { return now },
	})

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deleted)
}

// Grace=0 is the backend-switch case: everything on the old backend is known to
// be abandoned, so even a just-created sandbox must be reaped.
func TestReapOrphanSandboxesZeroGraceIgnoresAge(t *testing.T) {
	now := time.Now()
	client := &fakeReaperClient{summaries: []RemoteSandboxSummary{
		{ID: "sbx-fresh", State: RemoteStateRunning, StartedAt: now},
	}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		TenantID: 7,
		Grace:    0,
		Now:      func() time.Time { return now },
	})

	require.NoError(t, err)
	require.Equal(t, 1, deleted)
}

// The reaper must not reach across configs, even when both live on the same
// provider account.
func TestReapOrphanSandboxesScopesToConfig(t *testing.T) {
	client := &fakeConfigSandboxClient{inventory: []RemoteSandboxSummary{
		summary("sb-a", "7", "cfg-a"),
		summary("sb-b", "7", "cfg-b"),
	}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		TenantID: 7,
		ConfigID: "cfg-a",
		BoundIDs: map[string]struct{}{},
	})
	require.NoError(t, err)
	require.Equal(t, 1, deleted)
	require.Equal(t, []string{"sb-a"}, client.deleted)
}

// guardedReaperClient records deletes from concurrent goroutines and can fail
// chosen deletes, which the guard tests need and fakeReaperClient cannot do.
type guardedReaperClient struct {
	mu             sync.Mutex
	summaries      []RemoteSandboxSummary
	deleted        []string
	deleteFailures map[string]error
}

func (c *guardedReaperClient) List(context.Context, RemoteListFilter) ([]RemoteSandboxSummary, error) {
	return c.summaries, nil
}

func (c *guardedReaperClient) Delete(_ context.Context, sandboxID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.deleteFailures[sandboxID]; err != nil {
		return err
	}
	c.deleted = append(c.deleted, sandboxID)
	return nil
}

func (c *guardedReaperClient) deletedIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.deleted...)
}

// sessionSandboxSummary is a per-session sandbox as metadata() tags it.
func sessionSandboxSummary(sandboxID string, key SessionSandboxKey, startedAt time.Time) RemoteSandboxSummary {
	return RemoteSandboxSummary{
		ID:        sandboxID,
		State:     RemoteStatePaused,
		StartedAt: startedAt,
		Metadata: map[string]string{
			remoteMetadataTenantID:  strconv.FormatUint(key.TenantID, 10),
			remoteMetadataSessionID: key.SessionID,
			remoteMetadataConfigID:  "cfg-a",
		},
	}
}

// guardedReap runs one guarded pass over client for tenant 7, config cfg-a.
func guardedReap(
	t *testing.T,
	client *guardedReaperClient,
	store SessionSandboxBindingStore,
	sessions SessionExistenceChecker,
	boundIDs map[string]struct{},
) (int, error) {
	t.Helper()
	return ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		BoundIDs: boundIDs,
		TenantID: 7,
		ConfigID: "cfg-a",
		Grace:    30 * time.Minute,
		Guard:    &OrphanGuard{Bindings: store, Sessions: sessions, LockWait: 50 * time.Millisecond},
	})
}

var orphanTestKey = SessionSandboxKey{TenantID: 7, SessionID: "session-a"}

// User machines are tagged with the config's tenant and config ID too, but
// their bindings live under machine keys, so they never appear in BoundIDs.
// Treating that as "unbound" would delete every shared machine.
func TestReapOrphanSandboxesSkipsUserMachines(t *testing.T) {
	machine := summary("sbx-user-machine", "7", "cfg-a")
	machine.Metadata[remoteMetadataAllocation] = MetadataAllocationUser
	client := &fakeConfigSandboxClient{inventory: []RemoteSandboxSummary{machine}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		TenantID: 7,
		ConfigID: "cfg-a",
	})

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deleted)
}

// A live session whose binding was lost adopts its sandbox by metadata on the
// next resolve. Deleting it would throw away the user's /workspace.
func TestOrphanGuardKeepsUnboundSandboxOfLiveSession(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour)
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, old),
	}}

	deleted, err := guardedReap(t, client, NewMemorySessionSandboxBindingStore(),
		&fakeSessionExistenceChecker{exists: true}, nil)

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

func TestOrphanGuardDeletesUnboundSandboxOfDeletedSession(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour)
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, old),
	}}

	deleted, err := guardedReap(t, client, NewMemorySessionSandboxBindingStore(),
		&fakeSessionExistenceChecker{exists: false}, nil)

	require.NoError(t, err)
	require.Equal(t, 1, deleted)
	require.Equal(t, []string{"sbx-a"}, client.deletedIDs())
}

// A binding that names a different sandbox makes this one a leftover
// duplicate, even while the session is alive.
func TestOrphanGuardDeletesDuplicateOfLiveBinding(t *testing.T) {
	ctx := context.Background()
	old := time.Now().Add(-2 * time.Hour)
	store := NewMemorySessionSandboxBindingStore()
	created, err := store.Create(ctx, orphanTestKey, validSessionSandboxBinding(orphanTestKey, "sbx-current"))
	require.NoError(t, err)
	require.True(t, created)
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-current", orphanTestKey, old),
		sessionSandboxSummary("sbx-leftover", orphanTestKey, old),
	}}

	deleted, err := guardedReap(t, client, store, &fakeSessionExistenceChecker{exists: true},
		map[string]struct{}{"sbx-current": {}})

	require.NoError(t, err)
	require.Equal(t, 1, deleted)
	require.Equal(t, []string{"sbx-leftover"}, client.deletedIDs())
}

// BoundIDs is a snapshot and can miss a binding (a Redis Cluster SCAN reaches
// one node, or the binding was written after the snapshot). The re-read under
// the lock must still keep the sandbox.
func TestOrphanGuardKeepsSandboxBoundAfterSnapshot(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySessionSandboxBindingStore()
	_, err := store.Create(ctx, orphanTestKey, validSessionSandboxBinding(orphanTestKey, "sbx-a"))
	require.NoError(t, err)
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, time.Now().Add(-2*time.Hour)),
	}}

	deleted, err := guardedReap(t, client, store, &fakeSessionExistenceChecker{exists: false},
		map[string]struct{}{})

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

// The race this guard exists for: a resolve holds the session's lifecycle
// lock and adopts the sandbox while the reaper is waiting. The session checker
// says "gone", so the sandbox survives only if the binding is read after the
// adopter releases the lock, not before the reaper asked for it.
func TestOrphanGuardKeepsSandboxAdoptedWhileWaitingForLock(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySessionSandboxBindingStore()
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, time.Now().Add(-2*time.Hour)),
	}}

	locked := make(chan struct{})
	adopted := make(chan error, 1)
	go func() {
		adopted <- store.WithLifecycleLock(ctx, orphanTestKey, func(lockCtx context.Context) error {
			close(locked)
			// Give the reaper time to start waiting on this lock.
			time.Sleep(100 * time.Millisecond)
			_, err := store.Create(lockCtx, orphanTestKey, validSessionSandboxBinding(orphanTestKey, "sbx-a"))
			return err
		})
	}()
	<-locked

	deleted, err := ReapOrphanSandboxes(ctx, OrphanReaperDeps{
		Client:   client,
		TenantID: 7,
		ConfigID: "cfg-a",
		Grace:    30 * time.Minute,
		Guard: &OrphanGuard{
			Bindings: store,
			Sessions: &fakeSessionExistenceChecker{exists: false},
			LockWait: 5 * time.Second,
		},
	})

	require.NoError(t, <-adopted)
	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

// A session busy resolving costs only its own candidate: the reaper gives up
// on the lock, keeps the sandbox for the next pass, and reports why.
func TestOrphanGuardKeepsCandidateWhenLockIsBusy(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySessionSandboxBindingStore()
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, time.Now().Add(-2*time.Hour)),
	}}

	locked := make(chan struct{})
	release := make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- store.WithLifecycleLock(ctx, orphanTestKey, func(context.Context) error {
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked

	deleted, err := guardedReap(t, client, store, &fakeSessionExistenceChecker{exists: false}, nil)
	close(release)

	require.NoError(t, <-held)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

// Without a session tag there is no lifecycle lock to take and no session to
// look up, so nothing proves the sandbox is abandoned.
func TestOrphanGuardKeepsSandboxWithoutSessionMetadata(t *testing.T) {
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		summary("sbx-untagged", "7", "cfg-a"),
	}}

	deleted, err := guardedReap(t, client, NewMemorySessionSandboxBindingStore(),
		&fakeSessionExistenceChecker{exists: false}, nil)

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

// A database blip must not read as "session deleted".
func TestOrphanGuardKeepsUnboundSandboxWhenSessionLookupFails(t *testing.T) {
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-a", orphanTestKey, time.Now().Add(-2*time.Hour)),
	}}

	deleted, err := guardedReap(t, client, NewMemorySessionSandboxBindingStore(),
		&fakeSessionExistenceChecker{err: errors.New("database unavailable")}, nil)

	require.Error(t, err)
	require.Zero(t, deleted)
	require.Empty(t, client.deletedIDs())
}

// A sandbox the provider already lost is the outcome the sweep wanted.
func TestOrphanGuardCountsAlreadyDeletedSandboxAsRemoved(t *testing.T) {
	client := &guardedReaperClient{
		summaries: []RemoteSandboxSummary{
			sessionSandboxSummary("sbx-a", orphanTestKey, time.Now().Add(-2*time.Hour)),
		},
		deleteFailures: map[string]error{"sbx-a": &RemoteError{Kind: RemoteErrorKindNotFound}},
	}

	deleted, err := guardedReap(t, client, NewMemorySessionSandboxBindingStore(),
		&fakeSessionExistenceChecker{exists: false}, nil)

	require.NoError(t, err)
	require.Equal(t, 1, deleted)
}

func TestReapOrphanSandboxesReportsDeleteFailures(t *testing.T) {
	client := &fakeConfigSandboxClient{
		inventory:      []RemoteSandboxSummary{summary("sbx-a", "7", "cfg-a"), summary("sbx-b", "7", "cfg-a")},
		deleteFailures: map[string]error{"sbx-a": errors.New("provider unavailable")},
	}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:   client,
		TenantID: 7,
		ConfigID: "cfg-a",
	})

	require.ErrorContains(t, err, "sbx-a")
	require.Equal(t, 1, deleted)
	require.Equal(t, []string{"sbx-b"}, client.deleted)
}

func TestBoundSandboxIDsReadsOnlyTheTenantsBindings(t *testing.T) {
	ctx := context.Background()
	store := NewMemorySessionSandboxBindingStore()
	mine := SessionSandboxKey{TenantID: 7, SessionID: "session-a"}
	other := SessionSandboxKey{TenantID: 8, SessionID: "session-b"}
	_, err := store.Create(ctx, mine, validSessionSandboxBinding(mine, "sbx-mine"))
	require.NoError(t, err)
	_, err = store.Create(ctx, other, validSessionSandboxBinding(other, "sbx-other"))
	require.NoError(t, err)

	bound, err := BoundSandboxIDs(ctx, store, 7)

	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"sbx-mine": {}}, bound)
}

// Kept sandboxes do not use up the budget; only deletes count.
func TestReapOrphanSandboxesStopsAtMaxDeletes(t *testing.T) {
	old := time.Now().Add(-2 * time.Hour)
	live := SessionSandboxKey{TenantID: 7, SessionID: "session-live"}
	gone := func(n string) SessionSandboxKey {
		return SessionSandboxKey{TenantID: 7, SessionID: "session-gone-" + n}
	}
	client := &guardedReaperClient{summaries: []RemoteSandboxSummary{
		sessionSandboxSummary("sbx-live", live, old),
		sessionSandboxSummary("sbx-1", gone("1"), old),
		sessionSandboxSummary("sbx-2", gone("2"), old),
		sessionSandboxSummary("sbx-3", gone("3"), old),
	}}
	sessions := &fakeSessionExistenceChecker{results: []bool{true, false, false, false}}

	deleted, err := ReapOrphanSandboxes(context.Background(), OrphanReaperDeps{
		Client:     client,
		TenantID:   7,
		ConfigID:   "cfg-a",
		Grace:      30 * time.Minute,
		Guard:      &OrphanGuard{Bindings: NewMemorySessionSandboxBindingStore(), Sessions: sessions},
		MaxDeletes: 2,
	})

	require.NoError(t, err)
	require.Equal(t, 2, deleted)
	require.Equal(t, []string{"sbx-1", "sbx-2"}, client.deletedIDs())
}
