// Package sandbox: orphan sandbox reconciliation.
//
// Session sandboxes are created with onTimeout=pause + autoResume (see
// buildSessionCreateRequest), so the provider TTL PAUSES them rather than
// destroying them. When a binding is replaced — the CAS that happens when a
// workspace switches provider — or lost (Redis TTL, process restart), the old
// sandbox ID disappears from our records while the sandbox itself lingers in a
// paused state, consuming snapshot storage and money.
//
// Neither existing cleanup path covers that: session deletion works from a
// live binding, and the lifecycle's orphan cleanup is lazy, triggering only
// when someone touches the binding that has already been overwritten.
//
// This reconciliation loop closes the gap by enumerating the provider's
// sandboxes via the tenant metadata every sandbox is tagged with, comparing
// against the authoritative bindings, and deleting what is unbound. Paused
// sandboxes MUST be included: they are precisely the leaked ones.
//
// "Unbound" alone does not make a sandbox an orphan. A live session whose
// binding was lost gets its sandbox back through recoverOwned, which adopts it
// by metadata on the next resolve, /workspace intact. A scheduled sweep
// therefore runs with an OrphanGuard, which re-checks every candidate under
// the session's lifecycle lock - the lock adoption itself holds - and deletes
// only when the session is gone or its binding names a different sandbox.
package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// orphanGuardLockWait bounds the wait for one session's lifecycle lock. A
// session that is resolving right now is in use, so it costs only this
// candidate, which the next pass sees again, rather than stalling the sweep.
const orphanGuardLockWait = 2 * time.Second

// orphanGuardCheckTimeout bounds the binding read, session lookup and delete
// performed while the lock is held.
const orphanGuardCheckTimeout = 30 * time.Second

// orphanReaperClient is the narrow slice of RemoteSandboxClient the reaper
// needs, declared separately so tests can supply a small fake.
type orphanReaperClient interface {
	List(ctx context.Context, filter RemoteListFilter) ([]RemoteSandboxSummary, error)
	Delete(ctx context.Context, sandboxID string) error
}

// OrphanReaperDeps configures one reconciliation pass for a single tenant.
type OrphanReaperDeps struct {
	Client orphanReaperClient

	// BoundIDs is the set of sandbox IDs the binding store still considers
	// owned. Anything outside this set is a deletion candidate.
	BoundIDs map[string]struct{}

	TenantID uint64

	// ConfigID scopes the sweep to one sandbox config. Empty means the
	// deployment default config. Sweeping by tenant alone would delete
	// sandboxes belonging to a sibling config on the same provider account.
	ConfigID string

	// Grace protects freshly created sandboxes that may not be bound yet.
	// Pass 0 when reaping deliberately (e.g. before a backend switch), where
	// every sandbox on the old backend is known to be abandoned.
	Grace time.Duration

	// Guard, when set, decides each candidate under its session's lifecycle
	// lock instead of deleting it on BoundIDs alone. BoundIDs is then only a
	// cheap pre-filter: a snapshot taken before the loop can be stale by the
	// time a candidate is reached. Scheduled sweeps must set it; a deliberate
	// release of a whole backend may leave it nil.
	Guard *OrphanGuard

	// MaxDeletes stops the pass once this many sandboxes are deleted; zero
	// means no limit. It bounds the damage of a wrong "session is gone"
	// answer, which would otherwise make every unbound sandbox a candidate.
	MaxDeletes int

	Now func() time.Time
}

// OrphanGuard re-checks an unbound candidate where adoption cannot race it.
type OrphanGuard struct {
	Bindings SessionSandboxBindingStore

	// Sessions reports whether the session still exists. A nil checker keeps
	// every unbound sandbox, because nothing can prove its session ended.
	Sessions SessionExistenceChecker

	// LockWait overrides orphanGuardLockWait; tests shorten it.
	LockWait time.Duration
}

// ReapOrphanSandboxes deletes unbound sandboxes for one tenant and reports how
// many were removed. Failures do not stop the sweep but are returned joined.
func ReapOrphanSandboxes(ctx context.Context, deps OrphanReaperDeps) (int, error) {
	if deps.Client == nil {
		return 0, fmt.Errorf("sandbox: orphan reaper requires a client")
	}
	if deps.Guard != nil && deps.Guard.Bindings == nil {
		return 0, fmt.Errorf("sandbox: orphan guard requires a binding store")
	}
	now := deps.Now
	if now == nil {
		now = time.Now
	}

	summaries, err := deps.Client.List(ctx, configSandboxFilter(deps.TenantID, deps.ConfigID))
	if err != nil {
		return 0, fmt.Errorf(
			"sandbox: list workspace %d config %q sandboxes: %w",
			deps.TenantID, NormalizeConfigID(deps.ConfigID), err)
	}

	cutoff := now().Add(-deps.Grace)
	deleted := 0
	var failures []error
	for _, summary := range summaries {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			break
		}
		if deps.MaxDeletes > 0 && deleted >= deps.MaxDeletes {
			break
		}
		// User machines carry the same tenant and config tags but are bound
		// under machine keys that BoundIDs never holds. UserMachineGC owns
		// their reclamation.
		if summary.Metadata[remoteMetadataAllocation] == MetadataAllocationUser {
			continue
		}
		if _, bound := deps.BoundIDs[summary.ID]; bound {
			continue
		}
		if deps.Grace > 0 && !summary.StartedAt.IsZero() && summary.StartedAt.After(cutoff) {
			continue
		}
		if deps.Guard != nil {
			removed, err := deps.Guard.reapIfOrphan(ctx, deps.Client, summary)
			if err != nil {
				failures = append(failures, fmt.Errorf("reap sandbox %s: %w", summary.ID, err))
			}
			if removed {
				deleted++
			}
			continue
		}
		if err := deps.Client.Delete(ctx, summary.ID); err != nil {
			// Keep going: one undeletable sandbox must not abort the sweep.
			failures = append(failures, fmt.Errorf("delete sandbox %s: %w", summary.ID, err))
			continue
		}
		deleted++
	}
	return deleted, errors.Join(failures...)
}

// reapIfOrphan deletes summary only if, under its session's lifecycle lock,
// the binding names another sandbox or the session no longer exists.
//
// Resolve, recoverOwned and createAndBind all run under that same lock, so
// while it is held no resolve can adopt or bind this sandbox: what is read
// here is still true when Delete runs. A sandbox whose metadata does not name
// a session cannot be locked or proven orphaned, so it is kept.
func (g *OrphanGuard) reapIfOrphan(
	ctx context.Context, client orphanReaperClient, summary RemoteSandboxSummary,
) (bool, error) {
	key, ok := sessionKeyFromMetadata(summary.Metadata)
	if !ok {
		return false, nil
	}
	wait := g.LockWait
	if wait <= 0 {
		wait = orphanGuardLockWait
	}

	// The cap applies to acquiring the lock only, as in markBindingKeysStale:
	// cancelling waitCtx abandons the wait, and the timer is stopped once fn
	// runs so the checks below get a budget of their own.
	waitCtx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	acquireTimer := time.AfterFunc(wait, cancelWait)
	defer acquireTimer.Stop()

	removed := false
	err := g.Bindings.WithLifecycleLock(waitCtx, key, func(lockCtx context.Context) error {
		acquireTimer.Stop()
		checkCtx, cancelCheck := context.WithTimeout(lockCtx, orphanGuardCheckTimeout)
		defer cancelCheck()

		orphan, err := g.isOrphanLocked(checkCtx, key, summary.ID)
		if err != nil || !orphan {
			return err
		}
		if err := client.Delete(checkCtx, summary.ID); err != nil && !CanReplaceRemoteBinding(err) {
			return err
		}
		removed = true
		return nil
	})
	return removed, err
}

// isOrphanLocked decides one candidate. The caller holds key's lifecycle lock.
func (g *OrphanGuard) isOrphanLocked(
	ctx context.Context, key SessionSandboxKey, sandboxID string,
) (bool, error) {
	binding, err := g.Bindings.Get(ctx, key)
	if err != nil {
		return false, fmt.Errorf("get binding of %s: %w", key, err)
	}
	if binding != nil {
		// Bound since the pre-filter snapshot: adoption or creation won.
		// Bound to another sandbox: this one is a leftover duplicate, the same
		// case cleanupOwnedDuplicates removes lazily.
		return binding.SandboxID != sandboxID, nil
	}
	if g.Sessions == nil {
		return false, nil
	}
	// No binding: a live session adopts this sandbox on its next resolve, so
	// only a session that is gone makes it an orphan. A lookup error keeps it.
	exists, err := g.Sessions.SessionExists(ctx, key)
	if err != nil {
		return false, err
	}
	return !exists, nil
}

// sessionKeyFromMetadata rebuilds the per-session key a sandbox was created
// for from the tags metadata() wrote on it.
func sessionKeyFromMetadata(metadata map[string]string) (SessionSandboxKey, bool) {
	tenantID, err := strconv.ParseUint(metadata[remoteMetadataTenantID], 10, 64)
	if err != nil {
		return SessionSandboxKey{}, false
	}
	key := SessionSandboxKey{TenantID: tenantID, SessionID: metadata[remoteMetadataSessionID]}
	if key.Validate() != nil {
		return SessionSandboxKey{}, false
	}
	return key, true
}

// BoundSandboxIDs returns the sandbox IDs that tenantID's per-session bindings
// name right now, as the pre-filter for ReapOrphanSandboxes. It is a snapshot
// and may under-report (a Redis Cluster SCAN reaches one node); OrphanGuard's
// per-candidate re-check is what keeps that from deleting a bound sandbox.
func BoundSandboxIDs(
	ctx context.Context, store SessionSandboxBindingStore, tenantID uint64,
) (map[string]struct{}, error) {
	scanner, ok := store.(tenantBindingScanner)
	if !ok {
		return nil, errors.New("sandbox: binding store cannot enumerate bindings")
	}
	keys, err := scanner.listTenantBindingKeys(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	bound := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		binding, err := store.Get(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("get binding of %s: %w", key, err)
		}
		if binding != nil && binding.SandboxID != "" {
			bound[binding.SandboxID] = struct{}{}
		}
	}
	return bound, nil
}
