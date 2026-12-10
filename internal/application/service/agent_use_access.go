package service

import (
	"context"
	"errors"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
)

// SetAgentUseAccess keeps usage authorization under workspace administrator control.
func (s *customAgentService) SetAgentUseAccess(ctx context.Context, id string, policy *types.AgentUseAccess) error {
	caller := types.CallerFromContext(ctx)
	scope, machine := types.TenantAPIKeyScopeFromContext(ctx)
	admin := types.TenantRoleIsTrusted(ctx) && caller.Role.HasPermission(types.TenantRoleAdmin)
	if (machine && !scope.FullAccess) || (!machine && !admin) {
		return apperrors.NewForbiddenError("workspace administrator required")
	}
	if policy == nil {
		return apperrors.NewBadRequestError("usage policy required")
	}
	if err := policy.Validate(); err != nil {
		return apperrors.NewBadRequestError(err.Error())
	}
	if err := s.repo.SetAgentUseAccess(ctx, caller.TenantID, id, policy); err != nil {
		if errors.Is(err, repository.ErrCustomAgentNotFound) {
			return ErrAgentNotFound
		}
		return err
	}
	return nil
}

func usableAgent(ctx context.Context, agent *types.CustomAgent) (*types.CustomAgent, error) {
	if !access.CanUseAgent(ctx, agent) {
		return nil, ErrAgentNotFound
	}
	return agent, nil
}
