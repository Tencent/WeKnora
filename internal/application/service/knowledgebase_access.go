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
func kbReadPermissions(ctx context.Context, shares access.KBShareLookup) *access.KBPermissions {
	if types.CallerFromContext(ctx).UserID == "" {
		shares = nil
	}
	return access.NewKBPermissions(ctx, shares)
}

// kbWritableIDs returns the target KBs the caller may modify: those of its own
// workspace that pass the Wiki ownership gate, and those shared with at
// least editor permission, capped by the caller's tenant role. Read grants
// never authorize writes.
//
// The caller must also be allowed to write KB content at all, as on the HTTP
// write routes: Contributor+ (a tenant Viewer, and the IM, embed and MCP
// endpoint principals that run as Viewer, stay read-only), or for a scoped API
// key the ingest capability, as in access.RequireKBWrite. roleEnforced mirrors
// the RBAC rollout switch, under which role checks only log.
func (s *sessionService) kbWritableIDs(ctx context.Context, targets types.SearchTargets) []string {
	caller := types.CallerFromContext(ctx)
	roleEnforced := s.cfg != nil && s.cfg.Tenant.IsRBACEnforced()
	scope, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	superuser := access.IsCrossTenantSuperuser(ctx, s.cfg)
	if apiKey {
		if !scope.FullAccess && !scope.HasCapability(types.APIKeyCapabilityIngest) {
			return nil
		}
	} else if roleEnforced && !superuser && !caller.Role.HasPermission(types.TenantRoleContributor) {
		return nil
	}
	ownership := access.OwnershipRequest{
		UserID: caller.UserID, Role: caller.Role, APIKey: apiKey,
		CrossTenantSuperuser: superuser, Enforce: roleEnforced,
	}
	var creators map[string]string
	lookup := func(id string) (string, error) {
		if creators == nil {
			creators = make(map[string]string)
			if s.knowledgeBaseService != nil {
				bases, err := s.knowledgeBaseService.GetKnowledgeBasesByIDsOnly(ctx, targets.GetAllKnowledgeBaseIDs())
				if err != nil {
					return "", err
				}
				for _, kb := range bases {
					if kb != nil && kb.TenantID == caller.TenantID && !access.IsChatHistoryIndex(ctx, kb) {
						creators[kb.ID] = kb.CreatorID
					}
				}
			}
		}
		creator, ok := creators[id]
		if !ok {
			return "", access.ErrResourceNotFound
		}
		return creator, nil
	}
	var shares access.KBShareLookup = s.kbShareService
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
		if apiKey && !scope.AllowsKnowledgeBase(target.KnowledgeBaseID) {
			continue
		}
		writable := caller.TenantID != 0 && target.TenantID == caller.TenantID
		if writable {
			_, err := access.CheckOwnershipOrRole(ownership, types.TenantRoleAdmin, func() (string, error) {
				return lookup(target.KnowledgeBaseID)
			})
			writable = err == nil
		} else {
			writable, _ = permissions.Check(target.KnowledgeBaseID, types.OrgRoleEditor)
		}
		if writable {
			ids = append(ids, target.KnowledgeBaseID)
		}
	}
	return ids
}

func resolveKBReadTenant(ctx context.Context, kb *types.KnowledgeBase, shares access.KBShareLookup) (uint64, error) {
	if kb != nil {
		allowed, err := kbReadPermissions(ctx, shares).Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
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
