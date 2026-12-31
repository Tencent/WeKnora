package access

import (
	"context"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
)

// IsCrossTenantSuperuser reports whether the caller's user attribute and the
// cluster-wide flag both allow bypassing workspace role gates. API-key and
// resource-scope authorization remain separate checks.
func IsCrossTenantSuperuser(ctx context.Context, cfg *config.Config) bool {
	u, _ := ctx.Value(types.UserContextKey).(*types.User)
	return IsCrossTenantSuperuserUser(u, cfg)
}

// IsCrossTenantSuperuserUser reports whether user has cross-tenant superuser
// privileges under cfg. Both the cluster-wide EnableCrossTenantAccess switch
// and user.CanAccessAllTenants must be true.
func IsCrossTenantSuperuserUser(user *types.User, cfg *config.Config) bool {
	if cfg == nil || cfg.Tenant == nil || !cfg.Tenant.EnableCrossTenantAccess {
		return false
	}
	return user != nil && user.CanAccessAllTenants
}
