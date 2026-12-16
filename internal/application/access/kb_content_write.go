package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types"
)

// AuthoritativeKBACL exposes the authoritative ACL projection of a server-loaded
// KB row to the HTTP adapters. A row that came from a full-row repository read
// is trusted as-is; anything else (a partial row, a handler-built stub) is
// re-read through KBMemberLookup so a bare row can never fall open as
// "tenant-visible" (review P1-2).
func AuthoritativeKBACL(
	ctx context.Context, members KBMemberLookup, kb *types.KnowledgeBase,
) (*types.KBAccessRecord, error) {
	return loadKBACL(ctx, members, kb)
}

// LoadKBACLByID is the batch-check counterpart of AuthoritativeKBACL: it
// resolves the authoritative ACL from a KB id alone (no row at hand). The
// service-layer write filter (kbWritableIDs) uses it to decide members-only
// targets.
func LoadKBACLByID(
	ctx context.Context, members KBMemberLookup, kbID string,
) (*types.KBAccessRecord, error) {
	return loadKBACLByID(ctx, members, kbID)
}

// CheckKBContentWrite implements the state-aware content-write role of design
// §2.2 (review P0-2). It decides whether the caller may write the *content* of
// one knowledge base:
//
//   - tenant-visibility KB: exactly the legacy OwnedKBOrAdmin matrix — the
//     workspace role covers Admin+, otherwise the caller must be the KB creator
//     while still meeting CreatorRoleFloor (a demoted creator is refused). The
//     machine/API-key and rollout (Enforce=false) shortcuts of
//     CheckOwnershipOrRole are preserved. This branch must NEVER widen to "any
//     Contributor of the same tenant" (ResolveKB reports Admin for same-tenant
//     tenant-visibility KBs, so a permission==Admin check alone would).
//
//   - members-only KB: it adds the KB-member path on top: a KB editor+ member
//     whose *effective* role (stored KB role capped by the workspace role) is
//     editor+ may write. The creator still needs CreatorRoleFloor and a
//     workspace Admin+ still overrides. members-only isolation is independent
//     of the RBAC rollout switch, matching the read resolver: EnableRBAC=false
//     must not reopen a restricted KB.
//
// The returned error keeps the adapter mapping distinct:
//   - nil: allowed.
//   - ErrResourceNotFound: the tenant-visibility creator lookup could not see the
//     resource; the handler should produce its own 404.
//   - ErrNotFound: the caller has no claim at all on a members-only KB (not a
//     member, not the creator, not an admin). Adapters answer 404 so membership
//     cannot be probed (D9).
//   - ErrOwnershipForbidden: the caller has a claim but not enough (non-creator
//     Contributor on a tenant KB, KB viewer member, KB editor member demoted to a
//     workspace Viewer, ...). Adapters answer 403.
//   - any other error: the ACL/role lookup failed; adapters must fail closed.
//
// lookup resolves the KB creator for the tenant-visibility branch. It may be nil
// only when that branch cannot be reached (the service-layer filter only calls
// this for members-only rows).
func CheckKBContentWrite(
	ctx context.Context,
	request OwnershipRequest,
	acl *types.KBAccessRecord,
	members KBMemberLookup,
	lookup func() (string, error),
) (OwnershipDecision, error) {
	var decision OwnershipDecision
	// Machine principals are authorized by the API-key gate (capabilities + KB
	// allow-list enforced by the stacked KBAccessWrite / service calls). The
	// tenant-visibility branch would short-circuit them too; doing it here keeps
	// both branches consistent and avoids a needless ACL lookup.
	if request.APIKey {
		return decision, nil
	}
	if acl == nil || !acl.Visibility.IsValid() {
		return decision, ErrKBACLUnavailable
	}
	if acl.Visibility != types.KBVisibilityMembers {
		// Tenant-visibility KBs keep the pre-ACL ownership matrix untouched.
		return CheckOwnershipOrRole(request, types.TenantRoleAdmin, lookup)
	}

	// Members-only KB: the workspace Admin/Owner override and the cross-tenant
	// superuser bypass the KB role entirely.
	if request.CrossTenantSuperuser || request.Role.HasPermission(types.TenantRoleAdmin) {
		return decision, nil
	}
	// The creator is an implicit KB admin, but only while holding
	// CreatorRoleFloor: a demoted creator loses the write path (P0-2). The
	// creator obviously knows the KB exists, so losing the floor is a role
	// problem (403), not a membership one (404).
	if request.UserID != "" && acl.CreatorID == request.UserID {
		if request.Role.HasPermission(CreatorRoleFloor) {
			return decision, nil
		}
		return decision, ErrOwnershipForbidden
	}
	if members == nil {
		decision.LookupFailed = true
		return decision, ErrKBACLUnavailable
	}
	if request.UserID == "" {
		// No human identity (worker/system/IM/embed synthetic principals):
		// members-only KBs are never writable through an anonymous principal.
		return decision, ErrNotFound
	}
	stored, err := members.MemberRole(ctx, acl.ID, request.UserID)
	if err != nil {
		decision.LookupFailed = true
		return decision, err
	}
	if !stored.IsValid() {
		// Not a member and not the creator/admin: 404 keeps the KB
		// indistinguishable from a missing one.
		return decision, ErrNotFound
	}
	// Effective KB role (design §5.4): a workspace Viewer is capped to viewer,
	// a Contributor to editor, an Admin/Owner keeps the stored role.
	effective := TenantCap(stored, request.Role)
	if effective.HasPermission(types.OrgRoleEditor) &&
		request.Role.HasPermission(types.TenantRoleContributor) {
		return decision, nil
	}
	return decision, ErrOwnershipForbidden
}
