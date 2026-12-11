package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// Service reads accept exact upstream grants. Otherwise cross-tenant reads
// require a user and organization permission resolved for the original caller.
func kbReadPermissions(
	ctx context.Context, shares access.KBShareLookup, members access.KBMemberLookup,
) *access.KBPermissions {
	if types.CallerFromContext(ctx).UserID == "" {
		shares = nil
	}
	return access.NewKBPermissions(ctx, shares, members)
}

// kbWritableIDs returns the target KBs the caller may modify: those of its own
// workspace, and those shared to it with at least editor permission (capped by
// the caller's tenant role). A read grant — a viewer share or a shared agent's
// scope — never makes a KB writable.
//
// The caller must also be allowed to write KB content at all, as on the HTTP
// write routes: Contributor+ (a tenant Viewer, and the IM, embed and MCP
// endpoint principals that run as Viewer, stay read-only), or for a scoped API
// key the ingest capability, as in access.RequireKBWrite. roleEnforced mirrors
// the RBAC rollout switch, under which role checks only log.
//
// This is the service-layer twin of the HTTP KBContentWrite guard (design §2.2
// / review P0-2). A tenant-visibility target keeps the pre-ACL rule (same
// workspace, Contributor+); a members-only target needs an explicit content
// write claim: workspace Admin+, the creator with Contributor+, or a KB editor+
// member capped by the workspace role. members-only isolation ignores the
// rollout switch, exactly like the read resolver, and a scoped API key only
// writes a members-only KB through an explicit allow-list (or full access).
// Agent wiki/assistant write tools consume WritableKBIDs, so this single
// state-aware decision also gates the tool targets without a second policy.
func kbWritableIDs(
	ctx context.Context,
	shares access.KBShareLookup,
	members access.KBMemberLookup,
	targets types.SearchTargets,
	roleEnforced bool,
) []string {
	caller := types.CallerFromContext(ctx)
	scope, isAPIKey := types.TenantAPIKeyScopeFromContext(ctx)
	if isAPIKey {
		if !scope.FullAccess && !scope.HasCapability(types.APIKeyCapabilityIngest) {
			return nil
		}
	} else if roleEnforced && !caller.Role.HasPermission(types.TenantRoleContributor) {
		return nil
	}
	if caller.UserID == "" {
		shares = nil
	}
	permissions := access.NewKBSharePermissions(ctx, shares, caller.TenantID, caller.Role)
	seen := make(map[string]bool, len(targets))
	var ids []string
	for _, target := range targets {
		if target == nil || target.KnowledgeBaseID == "" || seen[target.KnowledgeBaseID] {
			continue
		}
		seen[target.KnowledgeBaseID] = true
		writable := false
		if caller.TenantID != 0 && target.TenantID == caller.TenantID {
			writable = sameTenantKBContentWritable(
				ctx, caller, scope, isAPIKey, target.KnowledgeBaseID, members, roleEnforced,
			)
		}
		if !writable {
			writable, _ = permissions.Check(target.KnowledgeBaseID, types.OrgRoleEditor)
		}
		if writable {
			ids = append(ids, target.KnowledgeBaseID)
		}
	}
	return ids
}

// sameTenantKBContentWritable is the service-side mirror of
// access.CheckKBContentWrite for one same-workspace target. Any ACL or role
// lookup failure is a denial: an unknown answer is never "writable".
func sameTenantKBContentWritable(
	ctx context.Context,
	caller types.Caller,
	scope types.TenantAPIKeyScope,
	isAPIKey bool,
	kbID string,
	members access.KBMemberLookup,
	roleEnforced bool,
) bool {
	acl, err := access.LoadKBACLByID(ctx, members, kbID)
	if err != nil {
		return false
	}
	if acl.Visibility != types.KBVisibilityMembers {
		// Tenant-visibility target: pre-ACL behaviour, no extra claim needed.
		return true
	}
	if isAPIKey {
		// Machine rule §5.3: a full-access key or an explicit allow-list is an
		// explicit grant; an empty-allow-list scoped key cannot reach a
		// members-only KB.
		if !scope.FullAccess && !scope.IsKnowledgeBaseRestricted() {
			return false
		}
		return types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID) == nil
	}
	_, evalErr := access.CheckKBContentWrite(
		ctx,
		access.OwnershipRequest{UserID: caller.UserID, Role: caller.Role, Enforce: roleEnforced},
		acl,
		members,
		nil,
	)
	return evalErr == nil
}

func resolveKBReadTenant(
	ctx context.Context, kb *types.KnowledgeBase, shares access.KBShareLookup, members access.KBMemberLookup,
) (uint64, error) {
	if kb != nil {
		allowed, err := kbReadPermissions(ctx, shares, members).Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
		if err == nil && allowed {
			return kb.TenantID, nil
		}
	}
	return 0, apperrors.NewForbiddenError("无权访问该知识库")
}

func requireKBWrite(ctx context.Context, kb *types.KnowledgeBase) (context.Context, error) {
	if err := access.RequireKBWrite(ctx, kb); err != nil {
		return ctx, apperrors.NewForbiddenError("无权修改该知识库")
	}
	return types.WithExecutionTenant(ctx, kb.TenantID), nil
}

func (s *knowledgeService) writableFAQKnowledgeBase(
	ctx context.Context,
	kbID string,
) (*types.KnowledgeBase, context.Context, error) {
	kb, err := s.validateFAQKnowledgeBase(ctx, kbID)
	if err != nil {
		return nil, ctx, err
	}
	ctx, err = requireKBWrite(ctx, kb)
	if err == nil {
		ctx, err = withKBWriteTenantInfo(ctx, kb, s.tenantRepo)
	}
	return kb, ctx, err
}

// A shared KB mutation must also resolve models/index backends against its
// owner. The authenticated caller remains unchanged when TenantInfo changes.
func withKBWriteTenantInfo(
	ctx context.Context,
	kb *types.KnowledgeBase,
	tenants interfaces.TenantRepository,
) (context.Context, error) {
	if tenant, ok := types.TenantInfoFromContext(ctx); ok && tenant != nil && tenant.ID == kb.TenantID {
		return ctx, nil
	}
	if tenants == nil {
		return ctx, apperrors.NewServiceUnavailableError("无法获取知识库所属空间")
	}
	tenant, err := tenants.GetTenantByID(ctx, kb.TenantID)
	if err != nil {
		return ctx, err
	}
	if tenant == nil || tenant.ID != kb.TenantID {
		return ctx, apperrors.NewNotFoundError("知识库所属空间不存在")
	}
	return context.WithValue(ctx, types.TenantInfoContextKey, tenant), nil
}
