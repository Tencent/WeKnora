package im

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// The router uses the same catalog as IM. Wire its live KB lookup before
// the public resource-grant route or channel workers start.
func (s *Service) configurePublicResourceGrants() {
	if catalog, ok := s.resourceCatalog.(interface {
		SetResourceGrantKBLookup(func(context.Context, string) (*types.KnowledgeBase, error))
	}); ok && s.kbService != nil {
		catalog.SetResourceGrantKBLookup(s.kbService.GetKnowledgeBaseByIDOnly)
	}
}

// IM platform identity is not a WeKnora user binding, even on owner-only channels.
type imMemberKBPolicy struct {
	kbs interfaces.KnowledgeBaseService
}

func (p imMemberKBPolicy) CheckMemberKB(ctx context.Context, kbID string, _ types.Caller) (types.OrgMemberRole, bool, error) {
	if p.kbs == nil {
		return "", false, access.ErrForbidden
	}
	kb, err := p.kbs.GetKnowledgeBaseByIDOnly(ctx, kbID)
	if err != nil {
		return "", false, err
	}
	if kb == nil || kb.ID != kbID {
		return "", false, access.ErrNotFound
	}
	return "", kb.MemberSharingEnabled, nil
}

// authorizeOutboundResource checks actual file ownership and live KB sharing.
// An answer can echo a user-supplied handle; appearing in that answer never
// grants access to another workspace's storage credentials.
func (s *Service) authorizeOutboundResource(
	ctx context.Context,
	tenant *types.Tenant,
	agent *types.CustomAgent,
	kbIDs []string,
	reference string,
) error {
	if tenant == nil || tenant.ID == 0 || s.resourceCatalog == nil {
		return access.ErrUnauthorized
	}
	caller := types.CallerFromContext(ctx)
	if caller.TenantID != tenant.ID {
		return access.ErrUnauthorized
	}
	physical, resource, err := s.resourceCatalog.ResolvePath(ctx, reference)
	if err != nil {
		return err
	}
	owner := secutils.ParseTenantIDFromStoragePath(physical)
	if resource != nil {
		owner = resource.TenantID
	}
	if owner == 0 {
		return access.ErrForbidden
	}
	originLookup, ok := s.resourceCatalog.(interface {
		GetResourceOriginKBIDs(context.Context, uint64, string) ([]string, error)
	})
	if !ok {
		return access.ErrForbidden
	}
	originIDs, err := originLookup.GetResourceOriginKBIDs(ctx, owner, reference)
	if err != nil {
		return err
	}
	kbs := make([]*types.KnowledgeBase, 0, len(originIDs))
	for _, kbID := range originIDs {
		if s.kbService == nil {
			return access.ErrForbidden
		}
		kb, err := s.kbService.GetKnowledgeBaseByIDOnly(ctx, kbID)
		if err != nil {
			return err
		}
		if kb == nil || kb.ID != kbID || kb.TenantID != owner || kb.MemberSharingEnabled {
			return access.ErrForbidden
		}
		kbs = append(kbs, kb)
	}
	if owner == tenant.ID {
		return secutils.ValidateStoragePathTenant(physical, owner)
	}
	bindings, ok := s.resourceCatalog.(interfaces.KBResourceLookup)
	if !ok || s.kbShareService == nil {
		return access.ErrForbidden
	}
	for _, kb := range kbs {
		if !outboundKBInScope(agent, kbIDs, kb.ID) {
			continue
		}
		grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: caller}, kb,
			types.OrgRoleViewer, s.kbShareService, nil)
		if err != nil {
			continue
		}
		if _, err := access.ResolveKBFile(ctx, grant, kb.ID, reference, s.resourceCatalog, bindings); err == nil {
			return nil
		}
	}
	return access.ErrForbidden
}

func outboundKBInScope(agent *types.CustomAgent, kbIDs []string, kbID string) bool {
	if len(kbIDs) != 0 {
		return slices.Contains(kbIDs, kbID)
	}
	if agent == nil {
		return true
	}
	switch agent.Config.KBSelectionMode {
	case "all":
		return true
	case "none":
		return false
	default:
		return slices.Contains(agent.Config.KnowledgeBases, kbID)
	}
}
