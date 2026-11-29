package access

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"reflect"

	"github.com/Tencent/WeKnora/internal/types"
)

type portalReadFactReuseKey struct{}

// WithPortalReadFactReuse explicitly enables read facts for a controlled request.
// This creates no phase or grant.
func WithPortalReadFactReuse(ctx context.Context) context.Context {
	return context.WithValue(ctx, portalReadFactReuseKey{}, true)
}

// WithoutPortalReadFactReuse preserves uncached facts for an operator control arm.
// It must be set before creating a phase; it is never a request header or user option.
func WithoutPortalReadFactReuse(ctx context.Context) context.Context {
	return context.WithValue(ctx, portalReadFactReuseKey{}, false)
}

// WithDefaultPortalReadFactReuse enables facts at the Hybrid retrieval entry.
// Explicit operator control modes survive. Other read/write entry points retain
// their existing behavior unless they also explicitly enable read facts.
func WithDefaultPortalReadFactReuse(ctx context.Context) context.Context {
	if _, configured := ctx.Value(portalReadFactReuseKey{}).(bool); configured {
		return ctx
	}
	return WithPortalReadFactReuse(ctx)
}

type portalReadFactIdentity struct {
	store        any
	subject      [32]byte
	kind, object string
}

type portalReadFactEntry struct {
	done  chan struct{}
	value any
	err   error
}

func portalReadFactSubject(ctx context.Context) ([32]byte, bool) {
	var zero [32]byte
	p, ok := ctx.Value(types.PrincipalContextKey).(types.Principal)
	caller := types.CallerFromContext(ctx)
	key, keyed := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || p.Type != types.PrincipalWebUser || p.ID == "" || caller.UserID != p.ID ||
		!keyed || key.KeyID == 0 || key.ScopeType != types.APIKeyScopeUserMCP || key.FullAccess ||
		!key.HasCapability(types.APIKeyCapabilityRetrieve) {
		return zero, false
	}
	encoded, err := json.Marshal(struct {
		Principal   types.Principal
		Caller      types.Caller
		Key         types.TenantAPIKeyScope
		PrivateUser string
	}{p, caller, key, types.PrivateKBReadUser(ctx)})
	if err != nil {
		return zero, false
	}
	return sha256.Sum256(encoded), true
}

func (phase *portalSnapshotPhase) readFact(
	ctx context.Context, store any, kind, object string,
	load func() (any, error), keep func(any) bool,
) (any, error) {
	if phase == nil || !phase.factsEnabled || store == nil ||
		!reflect.TypeOf(store).Comparable() {
		return load()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	subject, scoped := portalReadFactSubject(ctx)
	if !scoped {
		return load()
	}
	id := portalReadFactIdentity{store: store, subject: subject, kind: kind, object: object}
	phase.mu.Lock()
	entry, found := phase.facts[id]
	if !found && len(phase.facts) >= 256 {
		phase.mu.Unlock()
		return load()
	}
	if !found {
		if phase.facts == nil {
			phase.facts = make(map[portalReadFactIdentity]*portalReadFactEntry)
		}
		entry = &portalReadFactEntry{done: make(chan struct{})}
		phase.facts[id] = entry
	}
	phase.mu.Unlock()
	if found {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-entry.done:
		}
	} else {
		entry.value, entry.err = load()
		phase.mu.Lock()
		if entry.err != nil || !keep(entry.value) {
			delete(phase.facts, id)
		}
		close(entry.done)
		phase.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return entry.value, entry.err
}

func (phase *portalSnapshotPhase) privateOwner(
	ctx context.Context, store any, kb string, load func() (string, error),
) (string, error) {
	value, err := phase.readFact(ctx, store, "private-owner", kb,
		func() (any, error) { return load() }, func(v any) bool { return v == "" })
	if err != nil {
		return "", err
	}
	return value.(string), nil
}

// ReadPortalAccountActive is only for the local active-account fact. Independent
// employee/admission verifiers retain their own live contract and expiry checks.
// Failed/inactive reads are not retained. WithoutPortalSnapshotReads drops both
// this phase and the private-owner loader at every existing output boundary.
func ReadPortalAccountActive(
	ctx context.Context, store any, user string, load func() (bool, error),
) (bool, error) {
	phase, _ := ctx.Value(portalSnapshotPhaseKey{}).(*portalSnapshotPhase)
	value, err := phase.readFact(ctx, store, "account-active", user,
		func() (any, error) { return load() }, func(v any) bool { return v == true })
	if err != nil {
		return false, err
	}
	return value.(bool), nil
}
