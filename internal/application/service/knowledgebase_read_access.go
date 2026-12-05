package service

import (
	"context"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// SetKnowledgeBaseReadAccess never delegates authorization management to content editors.
func (s *knowledgeBaseService) SetKnowledgeBaseReadAccess(
	ctx context.Context, id string, policy *types.KBReadAccess,
) error {
	caller := types.CallerFromContext(ctx)
	scope, machine := types.TenantAPIKeyScopeFromContext(ctx)
	admin := types.TenantRoleIsTrusted(ctx) && caller.Role.HasPermission(types.TenantRoleAdmin)
	if (machine && !scope.FullAccess) || (!machine && !admin) {
		return apperrors.NewForbiddenError("workspace administrator required")
	}
	if policy == nil {
		return apperrors.NewBadRequestError("read access policy required")
	}
	if err := policy.Validate(); err != nil {
		return apperrors.NewBadRequestError(err.Error())
	}
	if err := types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, id); err != nil {
		return err
	}
	if err := s.repo.SetKnowledgeBaseReadAccess(ctx, caller.TenantID, id, policy); err != nil {
		if err == repository.ErrKnowledgeBaseNotFound {
			return apperrors.NewNotFoundError("knowledge base not found")
		}
		return err
	}
	return nil
}

// AuthorizeWorkspaceFileRead prevents a remembered resource handle or provider
// path from bypassing a restricted KB through the legacy /files proxy.
func (s *knowledgeBaseService) AuthorizeWorkspaceFileRead(
	ctx context.Context, reference string, bindings interfaces.MessageFileBindingLookup,
) error {
	caller := types.CallerFromContext(ctx)
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
		if scope.FullAccess {
			return nil
		}
	} else if types.TenantRoleIsTrusted(ctx) && caller.Role.HasPermission(types.TenantRoleAdmin) {
		return nil
	}
	kbs, err := s.repo.ListKnowledgeBasesByTenantID(ctx, caller.TenantID)
	if err != nil {
		return err
	}
	restricted := false
	for _, kb := range kbs {
		if kb.ReadAccess != nil && kb.ReadAccess.Mode != "workspace" {
			restricted = true
			break
		}
	}
	if !restricted {
		return nil
	}
	if bindings == nil {
		return access.ErrNotFound
	}
	owners, err := bindings.GetMessageFileBindings(ctx, caller.TenantID, reference, "")
	if err != nil {
		return err
	}
	if owners == nil {
		return access.ErrNotFound
	}
	for _, kb := range kbs {
		for _, id := range owners.KnowledgeBaseIDs {
			if kb.ID == id && access.CanReadOwnedKB(ctx, caller, kb) {
				return nil
			}
		}
	}
	// Files without a verifiable KB binding must use their object-scoped
	// endpoint (message artifact, avatar, attachment, etc.) instead.
	return access.ErrNotFound
}

func filterReadableOwnedKBs(ctx context.Context, kbs []*types.KnowledgeBase) []*types.KnowledgeBase {
	caller := types.CallerFromContext(ctx)
	visible := make([]*types.KnowledgeBase, 0, len(kbs))
	for _, kb := range kbs {
		if kb == nil || types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kb.ID) != nil {
			continue
		}
		if kb.TenantID != caller.TenantID || access.CanReadOwnedKB(ctx, caller, kb) ||
			access.HasKBGrant(ctx, kb.ID, kb.TenantID, types.OrgRoleViewer) {
			visible = append(visible, kb)
		}
	}
	return visible
}
