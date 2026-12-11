package access

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/types"
)

// ErrKBACLUnavailable means the ACL subsystem could not produce an
// authoritative visibility decision. Every caller must deny access.
var ErrKBACLUnavailable = errors.New("kb_acl: authoritative visibility unavailable")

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
