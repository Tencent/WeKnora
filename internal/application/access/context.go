package access

import (
	"context"
	"errors"
	"sync"

	"github.com/Tencent/WeKnora/internal/types"
)

// Context grants contain values, not mutable KB objects. Deriving a context
// copies the grant slice so parallel search branches cannot widen each other.
type kbGrant struct {
	caller     types.Caller
	kbID       string
	tenantID   uint64
	permission types.OrgMemberRole
	task       bool
}

// kbMemberVisibility is one cached members-only probe.
type kbMemberVisibility struct {
	membersOnly bool
	err         error
}

// sharedAgentVisibilityCache memoizes the members-only probe for one agent
// grant, so a batch of documents from the same KB does not repeat the ACL
// query (design §5.5). A pointer lives inside the context value; context
// cloning copies the pointer, so the mutex keeps concurrent branches safe.
type sharedAgentVisibilityCache struct {
	mu      sync.Mutex
	results map[string]kbMemberVisibility
}

func newSharedAgentVisibilityCache() *sharedAgentVisibilityCache {
	return &sharedAgentVisibilityCache{results: make(map[string]kbMemberVisibility)}
}

// membersOnly reports whether kbID is restricted to explicit members. Failures
// are cached and returned; callers deny on error (fail closed). A nil lookup
// is a legacy/unwired grant (unit tests) and keeps pre-ACL behaviour; the
// production container rejects a nil lookup at startup.
func (c *sharedAgentVisibilityCache) membersOnly(
	ctx context.Context, members KBMemberLookup, kbID string,
) (bool, error) {
	if members == nil {
		return false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if cached, ok := c.results[kbID]; ok {
		return cached.membersOnly, cached.err
	}
	membersOnly, err := MembersOnlyKB(ctx, members, kbID)
	c.results[kbID] = kbMemberVisibility{membersOnly: membersOnly, err: err}
	return membersOnly, err
}

type agentGrant struct {
	caller types.Caller
	scope  types.SharedAgentKBScope
	// members is nil only for unwired callers; see KBMemberLookup.
	members    KBMemberLookup
	visibility *sharedAgentVisibilityCache
}

// WithSharedAgent scopes execution after the caller has authorized this exact
// agent. Only its configured KBs receive read access; other source-tenant KBs
// and the source tenant's organization memberships are not inherited.
//
// members is the ACL lookup used to deny members-only KBs at the authorization
// level: a shared agent (all or selected) must never expose them (D10).
func WithSharedAgent(ctx context.Context, agent *types.CustomAgent, members KBMemberLookup) context.Context {
	grant := agentGrant{
		caller:     types.CallerFromContext(ctx),
		scope:      types.NewSharedAgentKBScope(agent),
		members:    members,
		visibility: newSharedAgentVisibilityCache(),
	}
	ctx = context.WithValue(ctx, types.SharedAgentGrantContextKey, grant)
	if agent == nil {
		return ctx
	}
	return types.WithExecutionTenant(ctx, agent.TenantID)
}

// HasKBGrant checks only previously resolved resource access. It never infers
// ownership from the execution tenant, and always reapplies API-key scope.
func HasKBGrant(ctx context.Context, kbID string, tenantID uint64, required types.OrgMemberRole) bool {
	if !required.IsValid() || types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID) != nil {
		return false
	}
	caller := types.CallerFromContext(ctx)
	if kbID == "" || tenantID == 0 {
		return false
	}
	grants, _ := ctx.Value(types.KBGrantsContextKey).([]kbGrant)
	for _, grant := range grants {
		if (caller.TenantID != 0 || grant.task) && grant.caller == caller && grant.kbID == kbID &&
			grant.tenantID == tenantID &&
			grant.permission.HasPermission(required) {
			return true
		}
	}
	grant, ok := ctx.Value(types.SharedAgentGrantContextKey).(agentGrant)
	if !ok || caller.TenantID == 0 || required != types.OrgRoleViewer || grant.caller != caller ||
		!grant.scope.Allows(kbID, tenantID) {
		return false
	}
	// D10: the agent scope does not carry visibility, so a members-only KB
	// must be rejected here as well as in ResolveKB (defence in depth).
	membersOnly, err := grant.visibility.membersOnly(ctx, grant.members, kbID)
	return err == nil && !membersOnly
}

// KBPermissions combines caller ownership, exact context grants and organization
// shares for one service operation. Pass nil shares when that entry point does
// not permit organization expansion (for example, a caller without a user).
type KBPermissions struct {
	ctx     context.Context
	caller  types.Caller
	shares  *KBSharePermissions
	members KBMemberLookup
	// aclCache/roleCache memoize the same-tenant visibility and effective role
	// per KB for the lifetime of one operation (design §5.3).
	aclCache  map[string]kbACLCacheEntry
	roleCache map[string]kbMemberRoleCacheEntry
}

type kbACLCacheEntry struct {
	acl *types.KBAccessRecord
	err error
}

type kbMemberRoleCacheEntry struct {
	role types.OrgMemberRole
	err  error
}

// NewKBPermissions resolves reads for one caller and operation. members is the
// ACL lookup; a nil lookup keeps pre-ACL semantics for unwired callers (unit
// tests) and is rejected by the production container at startup.
func NewKBPermissions(ctx context.Context, shares KBShareLookup, members KBMemberLookup) *KBPermissions {
	caller := types.CallerFromContext(ctx)
	return &KBPermissions{
		ctx:       ctx,
		caller:    caller,
		shares:    NewKBSharePermissions(ctx, shares, caller.TenantID, caller.Role),
		members:   members,
		aclCache:  make(map[string]kbACLCacheEntry),
		roleCache: make(map[string]kbMemberRoleCacheEntry),
	}
}

// acl returns the cached authoritative ACL for the KB within this operation.
func (p *KBPermissions) acl(kbID string) (*types.KBAccessRecord, error) {
	if cached, ok := p.aclCache[kbID]; ok {
		return cached.acl, cached.err
	}
	acl, err := loadKBACLByID(p.ctx, p.members, kbID)
	p.aclCache[kbID] = kbACLCacheEntry{acl: acl, err: err}
	return acl, err
}

// effectiveRole returns the cached effective same-tenant KB role.
func (p *KBPermissions) effectiveRole(kbID string) (types.OrgMemberRole, error) {
	if cached, ok := p.roleCache[kbID]; ok {
		return cached.role, cached.err
	}
	acl, err := p.acl(kbID)
	if err != nil {
		p.roleCache[kbID] = kbMemberRoleCacheEntry{err: err}
		return "", err
	}
	role, err := effectiveSameTenantRole(p.ctx, p.caller, acl, p.members)
	p.roleCache[kbID] = kbMemberRoleCacheEntry{role: role, err: err}
	return role, err
}

// Check combines caller ownership, exact grants and organization sharing.
//
// In the same-tenant branch a members-only KB is checked against the caller's
// effective KB role; tenant-visibility KBs keep the pre-ACL behaviour exactly
// (a same-tenant read check passes, write checks still require a grant).
func (p *KBPermissions) Check(kbID string, ownerTenantID uint64, required types.OrgMemberRole) (bool, error) {
	if kbID == "" || ownerTenantID == 0 || !required.IsValid() {
		return false, nil
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(p.ctx, kbID); err != nil {
		return false, err
	}
	if HasKBGrant(p.ctx, kbID, ownerTenantID, required) {
		return true, nil
	}
	if p.caller.TenantID == 0 {
		return false, nil
	}
	if p.caller.TenantID != ownerTenantID {
		return p.shares.Check(kbID, required)
	}
	acl, err := p.acl(kbID)
	if err != nil {
		// A KB that no longer exists is simply not readable; other lookup
		// failures stay errors so callers fail closed instead of guessing.
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if acl.Visibility != types.KBVisibilityMembers {
		return required == types.OrgRoleViewer, nil
	}
	role, err := p.effectiveRole(kbID)
	if err != nil || role == "" {
		return false, err
	}
	return role.HasPermission(required), nil
}
