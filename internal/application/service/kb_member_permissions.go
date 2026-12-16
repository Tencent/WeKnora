package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
)

// kbMemberCapability is the caller's resolved relationship to one KB
// (design §5.4 storage role vs tenant cap, §6.1 rows 8–9, §9.2 caller block).
type kbMemberCapability struct {
	// Caller is the authenticated identity (normalized).
	Caller types.Caller
	// SameTenant reports that the caller belongs to the KB's own workspace.
	// A cross-tenant reader (org-shared KB) must never see or manage members.
	SameTenant bool
	// CanManage reports the effective member-management ability (R1).
	CanManage bool
	// IsCreator reports that the caller is the KB creator.
	IsCreator bool
	// IsTenantAdmin reports the tenant Owner/Admin override.
	IsTenantAdmin bool
	// StoredRole is the caller's stored kb_members.role ("" when not a row).
	StoredRole types.OrgMemberRole
	// GrantCap is the highest role the caller may grant (R2). Every manager's
	// ceiling is admin today; kept as a field so a future tightening is a
	// one-line change and role_exceeds_grantor stays testable.
	GrantCap types.OrgMemberRole
	// MyKBRole is the caller's KB role as exposed by my_kb_role (design Q7).
	MyKBRole types.OrgMemberRole
}

// resolveMemberCapability resolves the caller's member-management relationship
// to kb. It never returns an authority error: callers distinguish "readable but
// not manageable" (ListMembers) from "must be refused" (mutations) themselves.
func (s *KBMemberService) resolveMemberCapability(
	ctx context.Context, kb *types.KnowledgeBase,
) (kbMemberCapability, error) {
	capability := kbMemberCapability{Caller: types.CallerFromContext(ctx).Normalize()}
	if kb == nil {
		return capability, nil
	}
	caller := capability.Caller
	if caller.TenantID != 0 && caller.TenantID == kb.TenantID {
		capability.SameTenant = true
	}
	if !capability.SameTenant {
		return capability, nil
	}
	if caller.UserID == "" || types.IsSyntheticUserID(caller.UserID) {
		return capability, nil
	}
	// Machine principals are not member managers. The member routes are
	// registered outside every apiKeyGroup (default-deny), so this is defence
	// in depth for a future wiring mistake rather than a reachable path.
	if _, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx); isAPIKey {
		return capability, nil
	}

	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		capability.IsTenantAdmin = true
		capability.CanManage = true
		capability.GrantCap = types.OrgRoleAdmin
		capability.MyKBRole = types.OrgRoleAdmin
		return capability, nil
	}

	// The stored row matters for both the members-state admin override (R1)
	// and my_kb_role disclosure (Q7).
	if kb.Visibility.Normalize() == types.KBVisibilityMembers {
		stored, err := s.repo.Get(ctx, kb.ID, types.KBMemberSubjectTypeUser, caller.UserID)
		if err != nil {
			return capability, err
		}
		if stored != nil {
			capability.StoredRole = stored.Role
			capability.MyKBRole = stored.Role
		}
	}

	if !caller.Role.HasPermission(types.TenantRoleContributor) {
		return capability, nil
	}
	if capability.StoredRole == types.OrgRoleAdmin {
		// R1: members-state KB admin with tenant Contributor+ may manage.
		capability.CanManage = true
		capability.GrantCap = types.OrgRoleAdmin
	}
	if kb.CreatorID != "" && kb.CreatorID == caller.UserID {
		// R1: creator override, but only with tenant Contributor+ (the check
		// above already returned for a demoted Viewer creator).
		capability.IsCreator = true
		capability.CanManage = true
		capability.GrantCap = types.OrgRoleAdmin
		capability.MyKBRole = types.OrgRoleAdmin
	}
	return capability, nil
}

// requireMemberManagement resolves the caller's capability and fails with
// ErrKBMemberNoAuthority unless the caller may mutate this KB's members (R1).
func (s *KBMemberService) requireMemberManagement(
	ctx context.Context, kb *types.KnowledgeBase,
) (kbMemberCapability, error) {
	capability, err := s.resolveMemberCapability(ctx, kb)
	if err != nil {
		return capability, err
	}
	if !capability.CanManage {
		return capability, ErrKBMemberNoAuthority
	}
	return capability, nil
}

// CheckSharedSurfaceReferences probes every sharing surface that references kb
// (design §7.2). A probe failure is wrapped in ErrKBVisibilityProbeFailed so
// the API fails closed with 503 instead of treating "unknown" as "no conflict".
func (s *KBMemberService) CheckSharedSurfaceReferences(
	ctx context.Context, kb *types.KnowledgeBase,
) (*types.KBSharedSurfaceRefs, error) {
	if s.probe == nil {
		return nil, fmt.Errorf("%w: visibility probe is not wired", ErrKBVisibilityProbeFailed)
	}
	refs, err := s.probe.Probe(ctx, kb)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrKBVisibilityProbeFailed, err)
	}
	return refs, nil
}

// KBVisibilityConflictError is returned by SetVisibility when the KB is still
// exposed through a sharing surface (design §7.2/§9.3). The handler maps it to
// 409 with details.reason/details.conflicts.
type KBVisibilityConflictError struct {
	// Reasons lists every blocking category in the design's deterministic order.
	Reasons []string
	// Refs is the probe result backing the conflict.
	Refs *types.KBSharedSurfaceRefs
}

// Error implements the error interface.
func (e *KBVisibilityConflictError) Error() string {
	if e == nil || len(e.Reasons) == 0 {
		return "kb visibility: sharing surfaces still reference this knowledge base"
	}
	return fmt.Sprintf(
		"kb visibility: sharing surfaces still reference this knowledge base (%v)", e.Reasons,
	)
}

// Reason returns the primary conflict reason (first blocking category).
func (e *KBVisibilityConflictError) Reason() string {
	if e == nil || len(e.Reasons) == 0 {
		return "kb_shared_to_org"
	}
	return e.Reasons[0]
}

// Details renders the §9.3 error details payload: `reason`, `reasons` (when a
// request hits more than one category) and `conflicts`.
func (e *KBVisibilityConflictError) Details() map[string]any {
	details := map[string]any{"reason": e.Reason()}
	if e == nil || e.Refs == nil {
		return details
	}
	if len(e.Reasons) > 1 {
		details["reasons"] = e.Reasons
	}
	details["conflicts"] = map[string]any{
		"org_shares":     e.Refs.OrgShares,
		"shared_agents":  e.Refs.SharedAgents,
		"embed_channels": e.Refs.EmbedChannels,
		"im_channels":    e.Refs.IMChannels,
		"automations":    e.Refs.Automations,
	}
	return details
}

// SetVisibility switches the KB visibility (design §7.2/§9.4).
//
//	tenant → members: only the creator or a workspace Owner/Admin may switch;
//	  every sharing surface must be free of the KB, otherwise 409 with the
//	  conflicting categories. On success the creator_id is backfilled from the
//	  caller when empty (legacy rows / API-key-created KBs), because the members
//	  state needs an owner identity.
//	members → tenant: allowed, audited; existing kb_members rows are kept (they
//	  become inert pre-provisioned rows, design R7) and no share is recreated.
//
// Switching to the same value is idempotent and is not audited.
//
// TODO(kb-acl): the probe and the UPDATE are not yet serialised in one
// transaction with a row lock (design §7.2 concurrency note: PG SELECT ... FOR
// UPDATE / SQLite BEGIN IMMEDIATE). A share created between probe and UPDATE
// can still widen exposure; the authorization-level D10 checks (PR-A) deny
// reads through that surface, so this is a defence-in-depth gap, not an
// exposure hole.
func (s *KBMemberService) SetVisibility(
	ctx context.Context, kbID string, visibility types.KBVisibility,
) (*types.KnowledgeBase, []types.KBVisibilityWarning, error) {
	if !visibility.IsValid() {
		return nil, nil, ErrKBMemberInvalidVisibility
	}
	kb, err := s.loadKB(ctx, kbID)
	if err != nil {
		return nil, nil, err
	}
	capability, err := s.resolveMemberCapability(ctx, kb)
	if err != nil {
		return nil, nil, err
	}
	if err := requireVisibilityAuthority(capability, kb); err != nil {
		return nil, nil, err
	}

	current := kb.Visibility.Normalize()
	if current == visibility {
		// Normalize the response too: a legacy row that never touched the
		// visibility column must not be serialized as an empty string.
		kb.Visibility = current
		s.decorateKBView(ctx, kb, capability)
		return kb, nil, nil
	}

	var warnings []types.KBVisibilityWarning
	if visibility == types.KBVisibilityMembers {
		refs, probeErr := s.CheckSharedSurfaceReferences(ctx, kb)
		if probeErr != nil {
			return nil, nil, probeErr
		}
		if refs.HasConflict() {
			conflictErr := &KBVisibilityConflictError{Reasons: refs.Reasons(), Refs: refs}
			s.recordVisibilityBlocked(ctx, kb, conflictErr)
			return nil, nil, conflictErr
		}
		warnings = refs.Warnings()
	}

	creatorBackfilled := false
	if visibility == types.KBVisibilityMembers && kb.CreatorID == "" {
		// The members state authorizes through creator_id, so a creator-less
		// legacy row would otherwise have no owner. Only a real user may be
		// recorded: the caller was already authenticated as a JWT principal by
		// the route guard.
		if capability.Caller.UserID == "" || types.IsSyntheticUserID(capability.Caller.UserID) {
			return nil, nil, ErrKBMemberNoAuthority
		}
		kb.CreatorID = capability.Caller.UserID
		creatorBackfilled = true
	}
	from := current
	kb.Visibility = visibility
	if err := s.kbRepo.UpdateKnowledgeBase(ctx, kb); err != nil {
		return nil, nil, err
	}
	if s.audit != nil {
		recordKBActivity(
			ctx, s.audit, kb.TenantID, kb.ID, types.AuditActionKBVisibilityChanged,
			"knowledge_base", kb.ID, types.AuditOutcomeSuccess, map[string]any{
				"from":               from,
				"to":                 visibility,
				"creator_backfilled": creatorBackfilled,
			},
		)
	}
	s.decorateKBView(ctx, kb, capability)
	return kb, warnings, nil
}

// requireVisibilityAuthority gates the visibility switch on the creator or a
// workspace Owner/Admin (design §6.1 row 9: the creator still needs tenant
// Contributor+; a demoted Viewer creator cannot switch).
func requireVisibilityAuthority(capability kbMemberCapability, kb *types.KnowledgeBase) error {
	if kb == nil {
		return ErrKBMemberNoAuthority
	}
	if capability.IsTenantAdmin {
		return nil
	}
	if capability.IsCreator && capability.Caller.Role.HasPermission(types.TenantRoleContributor) {
		return nil
	}
	return ErrKBMemberNoAuthority
}

// recordVisibilityBlocked appends the best-effort "switch rejected" audit row
// (design §9.8 kb.visibility_switch_blocked).
func (s *KBMemberService) recordVisibilityBlocked(
	ctx context.Context, kb *types.KnowledgeBase, conflict *KBVisibilityConflictError,
) {
	if s.audit == nil || kb == nil || conflict == nil {
		return
	}
	details := map[string]any{"reason": conflict.Reason(), "reasons": conflict.Reasons}
	if conflict.Refs != nil {
		details["conflicts"] = map[string]any{
			"org_shares":     conflict.Refs.OrgShares,
			"shared_agents":  conflict.Refs.SharedAgents,
			"embed_channels": conflict.Refs.EmbedChannels,
			"im_channels":    conflict.Refs.IMChannels,
			"automations":    conflict.Refs.Automations,
		}
	}
	recordKBActivity(
		ctx, s.audit, kb.TenantID, kb.ID, types.AuditActionKBVisibilitySwitchBlocked,
		"knowledge_base", kb.ID, types.AuditOutcomeDenied, details,
	)
}

// decorateKBView fills the response-only KB fields (visibility, my_kb_role,
// member_count — design §9.4/§9.6). The member count is best-effort: a
// transient count failure must not turn a successful switch into an error.
func (s *KBMemberService) decorateKBView(
	ctx context.Context, kb *types.KnowledgeBase, capability kbMemberCapability,
) {
	if kb == nil {
		return
	}
	kb.MyKBRole = capability.MyKBRole
	count, err := s.repo.CountByKB(ctx, kb.ID, "")
	if err != nil {
		logger.Warnf(ctx, "kb visibility: count members failed for %s: %v", kb.ID, err)
		return
	}
	kb.MemberCount = int(count)
}

// firstMembersOnlyKB returns the first id in ids that refers to a members-only
// knowledge base. It is the shared §7.3 guard for the sharing surfaces that
// accept explicit KB selections (shared agent, embed channel). An empty result
// with a non-nil error means the check could not be evaluated and the caller
// must reject (fail closed).
func firstMembersOnlyKB(
	ctx context.Context, membership access.KBMemberLookup, ids []string,
) (string, error) {
	if membership == nil {
		return "", errors.New("kb visibility: KBMemberLookup is not wired")
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		acl, err := membership.LoadKBACL(ctx, id)
		if err != nil {
			// A reference to a KB that no longer exists cannot expose anything.
			if errors.Is(err, access.ErrNotFound) {
				continue
			}
			return "", err
		}
		if acl != nil && acl.Visibility.Normalize() == types.KBVisibilityMembers {
			return id, nil
		}
	}
	return "", nil
}
