package middleware

import (
	"context"

	"github.com/Tencent/WeKnora/internal/config"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
)

type evaluationUserLookup interface {
	GetUserByID(context.Context, string) (*types.User, error)
}

type evaluationMemberLookup interface {
	GetMembership(context.Context, string, uint64) (*types.TenantMember, error)
}

// RequireEvaluationAdmin protects retained questions, evidence and corpus text
// even while the general RBAC rollout is in log-only mode. Membership lookup
// failures cannot inherit the authentication middleware's fallback Admin role.
func RequireEvaluationAdmin(
	users evaluationUserLookup, members evaluationMemberLookup, cfg *config.Config,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		deny := func() {
			_ = c.Error(apperrors.NewForbiddenError("Evaluation data requires workspace administrator access"))
			c.Abort()
		}
		ctx := c.Request.Context()
		if scope, ok := types.TenantAPIKeyScopeFromContext(ctx); ok {
			if scope.FullAccess || scope.HasCapability(types.APIKeyCapabilityRunEvaluations) {
				c.Next()
				return
			}
			deny()
			return
		}
		uid, ok := types.UserIDFromContext(ctx)
		tenant, tenantOK := types.TenantIDFromContext(ctx)
		if !ok || uid == "" || types.IsSyntheticUserID(uid) || !tenantOK || tenant == 0 ||
			users == nil || members == nil {
			deny()
			return
		}
		user, err := users.GetUserByID(ctx, uid)
		if err != nil || user == nil || user.ID != uid || !user.IsActive {
			deny()
			return
		}
		if cfg != nil && cfg.Tenant != nil && cfg.Tenant.EnableCrossTenantAccess && user.CanAccessAllTenants {
			c.Next()
			return
		}
		member, err := members.GetMembership(ctx, uid, tenant)
		if err != nil || member == nil || member.UserID != uid || member.TenantID != tenant ||
			member.Status != types.TenantMemberStatusActive || !member.DeletedAt.Time.IsZero() ||
			!member.Role.HasPermission(types.TenantRoleAdmin) {
			deny()
			return
		}
		c.Next()
	}
}
