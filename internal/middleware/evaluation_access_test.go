package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type evaluationAuthorityFixture struct {
	user   *types.User
	member *types.TenantMember
	err    error
}

func (f evaluationAuthorityFixture) GetUserByID(context.Context, string) (*types.User, error) {
	return f.user, f.err
}

func (f evaluationAuthorityFixture) GetMembership(context.Context, string, uint64) (*types.TenantMember, error) {
	return f.member, f.err
}

func TestEvaluationAdminRequiresLiveAuthority(t *testing.T) {
	for _, test := range []struct {
		name    string
		role    types.TenantRole
		active  bool
		status  types.TenantMemberStatus
		err     error
		allowed bool
	}{
		{"owner", types.TenantRoleOwner, true, types.TenantMemberStatusActive, nil, true},
		{"admin", types.TenantRoleAdmin, true, types.TenantMemberStatusActive, nil, true},
		{"viewer-stale-admin-context", types.TenantRoleViewer, true, types.TenantMemberStatusActive, nil, false},
		{"contributor", types.TenantRoleContributor, true, types.TenantMemberStatusActive, nil, false},
		{"suspended", types.TenantRoleOwner, true, types.TenantMemberStatusSuspended, nil, false},
		{"inactive", types.TenantRoleOwner, false, types.TenantMemberStatusActive, nil, false},
		{"lookup-failure", types.TenantRoleAdmin, true, types.TenantMemberStatusActive, errors.New("offline"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := evaluationAuthorityFixture{
				user:   &types.User{ID: "human", IsActive: test.active},
				member: &types.TenantMember{UserID: "human", TenantID: 7, Role: test.role, Status: test.status},
				err:    test.err,
			}
			ctx := types.WithExecutionTenant(t.Context(), 7)
			ctx = context.WithValue(ctx, types.UserIDContextKey, "human")
			ctx = types.WithCaller(ctx, types.Caller{UserID: "human", TenantID: 7, Role: types.TenantRoleAdmin})
			called := false
			router := gin.New()
			router.GET("/", RequireEvaluationAdmin(fixture, fixture, nil), func(c *gin.Context) {
				called = true
				c.Status(http.StatusOK)
			})
			response := httptest.NewRecorder()
			router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
			require.Equal(t, test.allowed, called, "general RBAC rollout cannot expose evaluation data")
		})
	}
}

func TestEvaluationAdminPreservesMachineCapabilities(t *testing.T) {
	for _, scope := range []types.TenantAPIKeyScope{
		{FullAccess: true},
		{Capabilities: types.StringArray{string(types.APIKeyCapabilityRunEvaluations)}},
		{},
	} {
		ctx := types.WithTenantAPIKeyScope(t.Context(), scope)
		called := false
		router := gin.New()
		router.GET("/", RequireEvaluationAdmin(nil, nil, nil), func(_ *gin.Context) { called = true })
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		require.Equal(t, scope.FullAccess || scope.HasCapability(types.APIKeyCapabilityRunEvaluations), called)
	}
}
