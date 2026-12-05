package access

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// CanUseAgent applies same-workspace usage restrictions. Cross-workspace
// recipients still need the existing organization-sharing authorization.
func CanUseAgent(ctx context.Context, agent *types.CustomAgent) bool {
	if agent == nil {
		return false
	}
	policy := agent.UseAccess
	if policy == nil || policy.Mode == "workspace" {
		return true
	}
	caller := types.CallerFromContext(ctx)
	if caller.TenantID != agent.TenantID {
		return true
	}
	if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
		return scope.FullAccess
	}
	if !types.TenantRoleIsTrusted(ctx) {
		return false
	}
	if caller.Role.HasPermission(types.TenantRoleAdmin) {
		return true
	}
	if !caller.Role.IsValid() {
		return false
	}
	if _, err := uuid.Parse(caller.UserID); err != nil {
		return false
	}
	return policy.Mode == "restricted" &&
		(slices.Contains(policy.UserIDs, caller.UserID) || slices.Contains(policy.Roles, caller.Role))
}
