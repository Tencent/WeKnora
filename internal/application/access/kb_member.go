package access

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"

	"github.com/Tencent/WeKnora/internal/types"
)

// ErrKBACLUnavailable means the ACL subsystem could not produce an
// authoritative visibility decision. Every caller must deny access.
var ErrKBACLUnavailable = errors.New("kb_acl: authoritative visibility unavailable")

// kbMembersEnforcement is the operational kill-switch for KB membership
// enforcement (design §12.3). It defaults to enabled; operators can set
// WEKNORA_TENANT_KB_ACL_MEMBERS_ENFORCEMENT=false and restart to fall back to
// the pre-ACL "same workspace is visible" behaviour without discarding
// kb_members rows. It is deliberately independent of EnableRBAC.
var kbMembersEnforcement = func() *atomic.Bool {
	var enabled atomic.Bool
	enabled.Store(true)
	if value := strings.TrimSpace(os.Getenv("WEKNORA_TENANT_KB_ACL_MEMBERS_ENFORCEMENT")); value != "" {
		enabled.Store(!strings.EqualFold(value, "false"))
	}
	return &enabled
}()

// SetKBMembersEnforcement toggles the kill-switch (tests and container wiring).
// Disabling it makes every KB look tenant-visible again.
func SetKBMembersEnforcement(enabled bool) { kbMembersEnforcement.Store(enabled) }

// KBMembersEnforcementEnabled reports the current kill-switch state.
func KBMembersEnforcementEnabled() bool { return kbMembersEnforcement.Load() }

// KBMemberLookup is the ACL dependency injected into the resolver, the
// KBPermissions batch checker and shared-agent grants. The production
// implementation is service.KBMemberService; the container rejects a nil
// lookup at startup so a running server always has one.
//
// Implementations must be safe for concurrent use and must not cache across
// requests.
type KBMemberLookup interface {
	// LoadKBACL returns the authoritative ACL of a knowledge base.
	LoadKBACL(ctx context.Context, kbID string) (*types.KBAccessRecord, error)
	// MemberRole returns the stored KB role of an active member, or "" when
	// the user is not a member.
	MemberRole(ctx context.Context, kbID, userID string) (types.OrgMemberRole, error)
	// MemberKBIDs returns the members-only KB IDs the user belongs to in the
	// tenant.
	MemberKBIDs(ctx context.Context, tenantID uint64, userID string) ([]string, error)
}

// aclFromRow returns the ACL projection of a repository-loaded row, or nil
// when the row is not authoritative. The ACLLoaded marker exists so a
// synthesised row (handlers that only know ID+tenant) can never be mistaken
// for a workspace-visible KB (review P1-2); the caller must then load the
// authoritative row through KBMemberLookup.
func aclFromRow(kb *types.KnowledgeBase) *types.KBAccessRecord {
	if kb == nil || kb.ID == "" || !kb.ACLLoaded || !kb.Visibility.IsValid() {
		return nil
	}
	return &types.KBAccessRecord{
		ID:         kb.ID,
		TenantID:   kb.TenantID,
		CreatorID:  kb.CreatorID,
		Visibility: kb.Visibility,
	}
}

// loadKBACL resolves the authoritative ACL for a knowledge base. A
// repository-loaded row is trusted as-is; anything else goes through the
// injected lookup so a bare row can never fall open as "tenant" (P1-2).
//
// A nil lookup means the ACL subsystem is not wired: unit tests and legacy
// callers that predate kb_members. The production container rejects a nil
// lookup at startup, so this fallback is unreachable from a running server;
// it keeps the pre-ACL "same tenant is visible" behaviour for those callers.
func loadKBACL(
	ctx context.Context, members KBMemberLookup, kb *types.KnowledgeBase,
) (*types.KBAccessRecord, error) {
	if kb == nil || kb.ID == "" {
		return nil, ErrNotFound
	}
	if !KBMembersEnforcementEnabled() {
		return &types.KBAccessRecord{
			ID:         kb.ID,
			TenantID:   kb.TenantID,
			CreatorID:  kb.CreatorID,
			Visibility: types.KBVisibilityTenant,
		}, nil
	}
	if acl := aclFromRow(kb); acl != nil {
		return acl, nil
	}
	if members == nil {
		return &types.KBAccessRecord{
			ID:         kb.ID,
			TenantID:   kb.TenantID,
			CreatorID:  kb.CreatorID,
			Visibility: types.KBVisibilityTenant,
		}, nil
	}
	acl, err := members.LoadKBACL(ctx, kb.ID)
	if err != nil {
		return nil, err
	}
	if acl == nil || !acl.Visibility.IsValid() {
		return nil, ErrKBACLUnavailable
	}
	return acl, nil
}

// loadKBACLByID resolves the authoritative ACL from a KB ID only. It is the
// batch-check counterpart of loadKBACL: KBPermissions receives IDs, not rows.
func loadKBACLByID(
	ctx context.Context, members KBMemberLookup, kbID string,
) (*types.KBAccessRecord, error) {
	if kbID == "" {
		return nil, ErrNotFound
	}
	if !KBMembersEnforcementEnabled() {
		return &types.KBAccessRecord{ID: kbID, Visibility: types.KBVisibilityTenant}, nil
	}
	if members == nil {
		// See loadKBACL: legacy/unwired callers keep pre-ACL semantics.
		return &types.KBAccessRecord{ID: kbID, Visibility: types.KBVisibilityTenant}, nil
	}
	acl, err := members.LoadKBACL(ctx, kbID)
	if err != nil {
		return nil, err
	}
	if acl == nil || !acl.Visibility.IsValid() {
		return nil, ErrKBACLUnavailable
	}
	return acl, nil
}

// MembersOnlyKB reports whether the KB is restricted to explicit members.
// Failures (lookup unavailable, invalid ACL) are returned to the caller, which
// must deny rather than assume the KB is tenant-visible.
func MembersOnlyKB(ctx context.Context, members KBMemberLookup, kbID string) (bool, error) {
	if kbID == "" {
		return false, ErrNotFound
	}
	if !KBMembersEnforcementEnabled() {
		return false, nil
	}
	if members == nil {
		return false, ErrKBACLUnavailable
	}
	acl, err := members.LoadKBACL(ctx, kbID)
	if err != nil {
		return false, err
	}
	if acl == nil || !acl.Visibility.IsValid() {
		return false, ErrKBACLUnavailable
	}
	return acl.Visibility == types.KBVisibilityMembers, nil
}

// FilterMembersOnlyKBs returns ids without the members-only KBs. Any lookup
// failure aborts the filter and must be treated by the caller as a denial.
func FilterMembersOnlyKBs(
	ctx context.Context, members KBMemberLookup, kbIDs []string,
) ([]string, error) {
	out := make([]string, 0, len(kbIDs))
	for _, kbID := range kbIDs {
		membersOnly, err := MembersOnlyKB(ctx, members, kbID)
		if err != nil {
			return nil, err
		}
		if !membersOnly {
			out = append(out, kbID)
		}
	}
	return out, nil
}

// TenantCap caps a stored KB role by the caller's workspace role (design
// §5.4): workspace Viewers never exceed viewer, Contributors never exceed
// editor, and Owner/Admin keep the stored role.
func TenantCap(kbRole types.OrgMemberRole, tenantRole types.TenantRole) types.OrgMemberRole {
	if !kbRole.IsValid() || !tenantRole.IsValid() {
		return ""
	}
	if tenantRole.HasPermission(types.TenantRoleAdmin) {
		return kbRole
	}
	if tenantRole.HasPermission(types.TenantRoleContributor) {
		return types.MinOrgRole(kbRole, types.OrgRoleEditor)
	}
	return types.OrgRoleViewer
}

// effectiveSameTenantRole derives the caller's effective KB role inside the
// KB's own tenant. It is the single read/write decision used by both ResolveKB
// and KBPermissions.Check (design §5.3):
//
//  1. workspace Owner/Admin: Admin override, never capped.
//  2. machine principals: a full-access or explicitly restricted API key is
//     an explicit grant; an empty allow-list key is limited to tenant KBs.
//  3. creator: Admin override, never capped (CreatorRoleFloor still gates
//     write routes separately).
//  4. tenant-visibility KB: pre-ACL behaviour, same tenant reads as Admin.
//  5. anonymous/synthetic principals can never be KB members.
//  6. explicit membership capped by the workspace role.
//
// An empty return value means "no access"; callers translate it to the
// resource-not-found response (D9) so membership cannot be probed.
func effectiveSameTenantRole(
	ctx context.Context,
	caller types.Caller,
	acl *types.KBAccessRecord,
	members KBMemberLookup,
) (types.OrgMemberRole, error) {
	if acl == nil || !acl.Visibility.IsValid() {
		return "", ErrKBACLUnavailable
	}
	caller = caller.Normalize()
	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		return types.OrgRoleAdmin, nil
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
		if scope.FullAccess || scope.IsKnowledgeBaseRestricted() {
			return types.OrgRoleAdmin, nil
		}
		if acl.Visibility != types.KBVisibilityMembers {
			return types.OrgRoleAdmin, nil
		}
		return "", nil
	}
	if caller.UserID != "" && acl.CreatorID == caller.UserID {
		return types.OrgRoleAdmin, nil
	}
	if acl.Visibility != types.KBVisibilityMembers {
		return types.OrgRoleAdmin, nil
	}
	if caller.UserID == "" || types.IsSyntheticUserID(caller.UserID) {
		return "", nil
	}
	if members == nil {
		// See loadKBACL: unreachable in a wired server, keeps pre-ACL callers
		// (unit tests) functional. A members row cannot exist for them anyway.
		return types.OrgRoleAdmin, nil
	}
	stored, err := members.MemberRole(ctx, acl.ID, caller.UserID)
	if err != nil {
		return "", err
	}
	if !stored.IsValid() {
		return "", nil
	}
	return TenantCap(stored, caller.Role), nil
}

// requestKBACL is the request-scoped cache the list filter uses (design §5.6).
// It prefetches the caller's members-only KB IDs with one indexed query, so a
// tenant-scoped list costs at most one extra lookup per listed members-only KB
// instead of one MemberRole query per KB. It implements KBMemberLookup itself
// so effectiveSameTenantRole applies unchanged — there is no second policy.
type requestKBACL struct {
	members KBMemberLookup
	acls    map[string]*types.KBAccessRecord
	aclErrs map[string]error
	roles   map[string]types.OrgMemberRole
	roleErr map[string]error
	// memberIDs is the caller's members-only KB set. memberIDsLoaded stays
	// false when the prefetch failed, in which case MemberRole falls back to
	// the underlying lookup.
	memberIDs       map[string]bool
	memberIDsLoaded bool
}

func newRequestKBACL(members KBMemberLookup) *requestKBACL {
	return &requestKBACL{
		members: members,
		acls:    make(map[string]*types.KBAccessRecord),
		aclErrs: make(map[string]error),
		roles:   make(map[string]types.OrgMemberRole),
		roleErr: make(map[string]error),
	}
}

// LoadKBACL caches the authoritative ACL projection per KB.
func (c *requestKBACL) LoadKBACL(ctx context.Context, kbID string) (*types.KBAccessRecord, error) {
	if acl, ok := c.acls[kbID]; ok {
		return acl, c.aclErrs[kbID]
	}
	if c.members == nil {
		acl := &types.KBAccessRecord{ID: kbID, Visibility: types.KBVisibilityTenant}
		c.acls[kbID], c.aclErrs[kbID] = acl, nil
		return acl, nil
	}
	acl, err := c.members.LoadKBACL(ctx, kbID)
	c.acls[kbID], c.aclErrs[kbID] = acl, err
	return acl, err
}

// MemberRole answers from the prefetched membership set when possible.
func (c *requestKBACL) MemberRole(
	ctx context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	if c.memberIDsLoaded && !c.memberIDs[kbID] {
		return "", nil
	}
	if role, ok := c.roles[kbID]; ok {
		return role, c.roleErr[kbID]
	}
	if c.members == nil {
		// Same legacy fallback as effectiveSameTenantRole: an unwired lookup
		// predates members-only KBs and cannot return a member role.
		return types.OrgRoleAdmin, nil
	}
	role, err := c.members.MemberRole(ctx, kbID, userID)
	c.roles[kbID], c.roleErr[kbID] = role, err
	return role, err
}

// MemberKBIDs delegates and remembers the result for the prefetch.
func (c *requestKBACL) MemberKBIDs(
	ctx context.Context, tenantID uint64, userID string,
) ([]string, error) {
	ids, err := c.members.MemberKBIDs(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	c.memberIDs = make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			c.memberIDs[id] = true
		}
	}
	c.memberIDsLoaded = true
	return ids, nil
}

func (c *requestKBACL) prefetchMemberKBIDs(ctx context.Context, tenantID uint64, userID string) {
	if _, err := c.MemberKBIDs(ctx, tenantID, userID); err != nil {
		// The filter stays correct without the prefetch: MemberRole is then
		// delegated per KB. A dropped row is always the fail-closed answer.
		c.memberIDsLoaded = false
	}
}

// FilterReadableKnowledgeBases applies the design §5.6 list filter: it keeps
// only the KBs the caller may read inside tenantID, using the same
// effectiveSameTenantRole decision as the resolver (no second policy).
//
// Filtering applies only to a request that is scoped to the caller's own
// workspace and has an authenticated user identity:
//   - worker/system contexts (WithExecutionTenant with no UserID) keep every
//     row: background tasks are not an end-user read surface and must not lose
//     rows because no human is attached;
//   - cross-tenant listings (a shared agent showing its source workspace) keep
//     every row here; those surfaces are filtered at their own authorization
//     boundary instead of being mistaken for a same-tenant list;
//   - machine principals follow the §5.3 rules: full-access/allow-list keys
//     keep everything the API-key gate allows, an empty-allow-list key loses
//     members-only KBs;
//   - synthetic principals (IM/embed) can never be KB members, so members-only
//     KBs are dropped for them.
//
// A row whose ACL or role cannot be resolved is dropped: an unknown answer is
// never "readable".
func FilterReadableKnowledgeBases(
	ctx context.Context, tenantID uint64, kbs []*types.KnowledgeBase, members KBMemberLookup,
) []*types.KnowledgeBase {
	caller := types.CallerFromContext(ctx).Normalize()
	if caller.TenantID == 0 || caller.TenantID != tenantID || caller.UserID == "" {
		return kbs
	}
	cache := newRequestKBACL(members)
	if members != nil && !types.IsSyntheticUserID(caller.UserID) {
		cache.prefetchMemberKBIDs(ctx, tenantID, caller.UserID)
	}
	var lookup KBMemberLookup
	if members != nil {
		lookup = cache
	}
	out := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb == nil || (kb.TenantID != 0 && kb.TenantID != tenantID) {
			continue
		}
		if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID); err != nil {
			continue
		}
		acl, err := loadKBACL(ctx, lookup, kb)
		if err != nil {
			continue
		}
		role, err := effectiveSameTenantRole(ctx, caller, acl, lookup)
		if err != nil || !role.HasPermission(types.OrgRoleViewer) {
			continue
		}
		out = append(out, kb)
	}
	return out
}

// rejectMembersOnlyKB fails closed when a cross-tenant surface (organization
// share, shared-agent grant) still references a members-only KB. D10 forbids
// any shared surface from exposing such a KB, so stale sharing data is denied
// at authorization time rather than trusted.
func rejectMembersOnlyKB(
	ctx context.Context, members KBMemberLookup, kb *types.KnowledgeBase,
) error {
	acl, err := loadKBACL(ctx, members, kb)
	if err != nil {
		return err
	}
	if acl.Visibility == types.KBVisibilityMembers {
		return ErrForbidden
	}
	return nil
}
