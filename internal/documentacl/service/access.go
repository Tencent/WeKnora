// Package service coordinates native authorization with document ACL state.
package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/documentacl/policy"
	"github.com/Tencent/WeKnora/internal/documentacl/store"
)

// ErrInvalidRequest reports missing or invalid document authorization input.
var ErrInvalidRequest = errors.New("invalid document ACL request")

// Repository loads persisted ACL state and verified identities for access decisions.
type Repository interface {
	Lookup(context.Context, int64, string) (store.State, error)
	Identities(context.Context, int64, string, time.Time) ([]policy.Identity, error)
}

// Authorizer evaluates document access against native permission and current ACL state.
type Authorizer struct {
	repository Repository
	now        func() time.Time
}

// New constructs the access service. The caller must supply native decisions
// and principals derived from the authenticated upstream context.
func New(repository Repository, now func() time.Time) *Authorizer {
	return &Authorizer{repository: repository, now: now}
}

// IsNativeSQLite reports whether the repository is operating in inherited-only SQLite mode.
func (a *Authorizer) IsNativeSQLite() bool {
	if a == nil {
		return false
	}
	repo, ok := a.repository.(interface{ IsNativeSQLite() bool })
	return ok && repo.IsNativeSQLite()
}

// Request binds a native access decision and principal to a document and its owner.
type Request struct {
	TenantID        int64
	KnowledgeID     string
	KnowledgeBaseID string
	NativeAllowed   bool
	Principal       policy.Principal
}

// CheckAccess returns false with an error if ACL state cannot be read. A caller
// must not treat an error as permission to fall back to native access.
func (a *Authorizer) CheckAccess(ctx context.Context, request Request) (bool, error) {
	if !request.NativeAllowed {
		return false, nil
	}
	if a == nil || a.repository == nil || a.now == nil || request.TenantID <= 0 || request.Principal.TenantID <= 0 ||
		strings.TrimSpace(request.KnowledgeID) == "" {
		return false, ErrInvalidRequest
	}
	now := a.now()
	if now.IsZero() {
		return false, ErrInvalidRequest
	}
	var state store.State
	var err error
	if request.KnowledgeBaseID != "" {
		bound, ok := a.repository.(interface {
			LookupInKnowledgeBase(context.Context, int64, string, string) (store.State, error)
		})
		if !ok {
			return false, ErrInvalidRequest
		}
		state, err = bound.LookupInKnowledgeBase(ctx, request.TenantID, request.KnowledgeID, request.KnowledgeBaseID)
	} else {
		state, err = a.repository.Lookup(ctx, request.TenantID, request.KnowledgeID)
	}
	if err != nil {
		return false, err
	}
	return a.readDecision(ctx, request.TenantID, request.Principal, now)(state)
}

// readDecision resolves native user mappings at most once per read, and
// only if a decision still depends on an external grant.
func (a *Authorizer) readDecision(
	ctx context.Context,
	tenant int64,
	principal policy.Principal,
	now time.Time,
) func(store.State) (bool, error) {
	// Caller-supplied mappings are not proof of external identity.
	principal.Identities = nil
	var mappingsLoaded bool
	return func(state store.State) (bool, error) {
		allowed := policy.Allowed(true, tenant, state.Protected, state.Policy, principal, now)
		if allowed || mappingsLoaded || principal.Kind != policy.User || !hasMappedGrant(state, now) {
			return allowed, nil
		}
		identities, err := a.repository.Identities(ctx, tenant, principal.ID, now)
		if err != nil {
			return false, err
		}
		principal.Identities = identities
		mappingsLoaded = true
		return policy.Allowed(true, tenant, state.Protected, state.Policy, principal, now), nil
	}
}

func hasMappedGrant(state store.State, now time.Time) bool {
	p := state.Policy
	if !state.Protected || p == nil || p.Status != policy.Active {
		return false
	}
	switch p.Mode {
	case policy.Restricted:
	case policy.External:
		if p.ExpiresAt == nil || !now.Before(*p.ExpiresAt) {
			return false
		}
	default:
		return false
	}
	for _, grant := range p.Grants {
		switch grant.Type {
		case policy.ExternalUser, policy.ExternalGroup, policy.ExternalOrg:
			return true
		}
	}
	return false
}

// UnrestrictedForTransfer applies the V1 restriction on copying, moving, and
// bulk export. The caller must separately enforce native and content access.
func (a *Authorizer) UnrestrictedForTransfer(ctx context.Context, tenant int64, kb, id string) (bool, error) {
	if a == nil || a.repository == nil || tenant <= 0 || strings.TrimSpace(kb) == "" || strings.TrimSpace(id) == "" {
		return false, ErrInvalidRequest
	}
	repository, ok := a.repository.(interface {
		LookupInKnowledgeBase(context.Context, int64, string, string) (store.State, error)
	})
	if !ok {
		return false, ErrInvalidRequest
	}
	state, err := repository.LookupInKnowledgeBase(ctx, tenant, id, kb)
	if err != nil {
		return false, err
	}
	return unrestrictedForTransfer(state), nil
}

func unrestrictedForTransfer(state store.State) bool {
	return !state.Protected &&
		(state.Policy == nil || (state.Policy.Mode == policy.Inherit && state.Policy.Status == policy.Active))
}

// KnowledgeBaseUnrestrictedForTransfer checks every document in one snapshot.
// A single protected or inconsistent document prevents copying the whole KB.
func (a *Authorizer) KnowledgeBaseUnrestrictedForTransfer(ctx context.Context, tenant int64, kb string) (bool, error) {
	if a == nil || a.repository == nil || tenant <= 0 || strings.TrimSpace(kb) == "" {
		return false, ErrInvalidRequest
	}
	repository, ok := a.repository.(scopeRepository)
	if !ok {
		return false, ErrInvalidRequest
	}
	documents, err := repository.ListForKnowledgeBase(ctx, tenant, kb)
	if err != nil {
		return false, err
	}
	for _, document := range documents {
		if document.KnowledgeID == "" || !unrestrictedForTransfer(document.State) {
			return false, nil
		}
	}
	return true, nil
}

// FolderUnrestrictedForTransfer checks exactly the source folder and its
// descendants. The adapter must supply the native-normalized nonempty path.
func (a *Authorizer) FolderUnrestrictedForTransfer(ctx context.Context, tenant int64, kb, folder string) (bool, error) {
	if a == nil || a.repository == nil || tenant <= 0 || strings.TrimSpace(kb) == "" || folder == "" {
		return false, ErrInvalidRequest
	}
	repository, ok := a.repository.(scopeRepository)
	if !ok {
		return false, ErrInvalidRequest
	}
	documents, err := repository.ListForKnowledgeBase(ctx, tenant, kb)
	if err != nil {
		return false, err
	}
	for _, document := range documents {
		if document.KnowledgeID == "" {
			return false, ErrInvalidRequest
		}
		if (document.FolderPath == folder || strings.HasPrefix(document.FolderPath, folder+"/")) &&
			!unrestrictedForTransfer(document.State) {
			return false, nil
		}
	}
	return true, nil
}
