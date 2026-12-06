package access

import (
	"context"
	"slices"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
)

// CanReadOwnedKB applies only the owning workspace's direct-read policy.
// Organization shares and authorized agent execution are separate grants.
func CanReadOwnedKB(ctx context.Context, caller types.Caller, kb *types.KnowledgeBase) bool {
	if kb == nil || caller.TenantID == 0 || caller.TenantID != kb.TenantID {
		return false
	}
	policy := kb.ReadAccess
	if policy == nil || policy.Mode == "workspace" {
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
	// Role grants apply to signed-in workspace users, not synthetic channel
	// owners. Embed/IM execution needs an independently authorized agent grant.
	if _, err := uuid.Parse(caller.UserID); err != nil {
		return false
	}
	if caller.UserID == kb.CreatorID {
		return true
	}
	return policy.Mode == "restricted" &&
		(slices.Contains(policy.UserIDs, caller.UserID) || slices.Contains(policy.Roles, caller.Role))
}
