package middleware

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/perftrace"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/gin-gonic/gin"
)

// PersonalMCPAuth reuses normal Auth and user_mcp ownership/membership checks.
// It only translates Bearer credentials and chooses a persisted default scope;
// a caller-specified workspace is still checked by the existing Auth layer.
func PersonalMCPAuth(tenants interfaces.TenantService, users interfaces.UserService, members interfaces.TenantMemberService, keys interfaces.TenantAPIKeyService, cfg *config.Config) gin.HandlerFunc {
	auth := Auth(tenants, users, members, keys, cfg)
	return func(c *gin.Context) {
		c.Request = c.Request.WithContext(logger.WithPrivatePayload(c.Request.Context()))
		token, ok := bearerToken(c)
		if !ok || keys == nil || users == nil {
			cause := perftrace.CauseKeyInvalid
			if ok && (keys == nil || users == nil) {
				cause = perftrace.CauseDependencyUnavailable
			}
			perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication,
				perftrace.WithFailure(perftrace.FailureAuthentication, cause,
					types.ErrTenantAPIKeyNotFound))
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		key, err := keys.AuthenticateAPIKey(c.Request.Context(), token)
		if err != nil || key == nil {
			cause := perftrace.CauseUnknown
			if err == nil || errors.Is(err, types.ErrTenantAPIKeyNotFound) {
				cause = perftrace.CauseKeyInvalid
			}
			if err == nil {
				err = types.ErrTenantAPIKeyNotFound
			}
			perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication,
				perftrace.WithFailure(perftrace.FailureAuthentication, cause, err))
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		keyScope := types.TenantAPIKeyScope{Capabilities: key.Capabilities}
		if !key.IsUserMCP() || key.FullAccess || key.OwnerUserID == nil ||
			!keyScope.HasCapability(types.APIKeyCapabilityRetrieve) {
			perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication,
				perftrace.WithFailure(perftrace.FailureAuthentication, perftrace.CausePermissionDenied,
					errors.New("personal key capability denied")))
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		owner, err := users.GetUserByID(c.Request.Context(), *key.OwnerUserID)
		if err != nil || owner == nil || !owner.IsActive {
			cause := perftrace.CauseUnknown
			if err == nil {
				cause = perftrace.CauseUserInactive
				err = errors.New("personal key owner unavailable")
			}
			perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication,
				perftrace.WithFailure(perftrace.FailureAuthentication, cause, err))
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		if c.GetHeader("X-Tenant-ID") == "" {
			var tenant uint64
			if key.PersonalScopeMode == "dynamic_all" {
				if members == nil {
					failure := perftrace.WithFailure(
						perftrace.FailureAuthentication, perftrace.CauseDependencyUnavailable,
						errors.New("personal membership service unavailable"),
					)
					perftrace.RecordFailure(
						c.Request.Context(), perftrace.FailureAuthentication, failure,
					)
					c.AbortWithStatus(http.StatusForbidden)
					return
				}
				liveMembers, err := members.ListByUser(c.Request.Context(), owner.ID)
				if err != nil {
					perftrace.RecordFailure(
						c.Request.Context(), perftrace.FailureAuthentication, err,
					)
					c.AbortWithStatus(http.StatusServiceUnavailable)
					return
				}
				for _, member := range liveMembers {
					if member != nil && member.Status == types.TenantMemberStatusActive && !member.DeletedAt.Valid && member.Role.IsValid() && (tenant == 0 || member.TenantID == owner.TenantID || member.TenantID < tenant && tenant != owner.TenantID) {
						tenant = member.TenantID
					}
				}
			}

			if key.PersonalScopeMode != "dynamic_all" {
				for _, scope := range key.TenantScopes {
					if scope.TenantID == owner.TenantID {
						tenant = scope.TenantID
						break
					}
					if tenant == 0 || scope.TenantID < tenant {
						tenant = scope.TenantID
					}
				}
			}
			if tenant == 0 {
				failure := perftrace.WithFailure(
					perftrace.FailureAuthentication, perftrace.CausePermissionDenied,
					errors.New("no authorized personal workspace"),
				)
				perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication, failure)
				c.AbortWithStatus(http.StatusForbidden)
				return
			}
			c.Request.Header.Set("X-Tenant-ID", strconv.FormatUint(tenant, 10))
		}
		c.Request.Header.Del("Authorization")
		c.Request.Header.Set("X-API-Key", token)
		auth(c)
		if c.IsAborted() {
			perftrace.RecordFailure(c.Request.Context(), perftrace.FailureAuthentication,
				errors.New("base authentication did not complete"))
		}
	}
}
