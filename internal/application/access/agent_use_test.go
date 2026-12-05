package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestAgentUseAccessRestrictsMembersAndSyntheticPrincipals(t *testing.T) {
	const user = "11111111-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		name   string
		role   types.TenantRole
		userID string
		policy *types.AgentUseAccess
		want   bool
	}{
		{name: "legacy", role: types.TenantRoleViewer, want: true},
		{
			name: "denied", role: types.TenantRoleContributor, userID: user,
			policy: &types.AgentUseAccess{Mode: "restricted"},
		},
		{
			name: "user grant", role: types.TenantRoleViewer, userID: user,
			policy: &types.AgentUseAccess{Mode: "restricted", UserIDs: []string{user}}, want: true,
		},
		{
			name: "role grant", role: types.TenantRoleViewer, userID: user,
			policy: &types.AgentUseAccess{Mode: "restricted", Roles: []types.TenantRole{types.TenantRoleViewer}},
			want:   true,
		},
		{
			name: "embed is not member", role: types.TenantRoleViewer, userID: "embed_visitor:7:v",
			policy: &types.AgentUseAccess{Mode: "restricted", Roles: []types.TenantRole{types.TenantRoleViewer}},
		},
		{name: "admin", role: types.TenantRoleAdmin, policy: &types.AgentUseAccess{Mode: "restricted"}, want: true},
		{
			name: "invalid mode", role: types.TenantRoleViewer, userID: user,
			policy: &types.AgentUseAccess{Mode: "unknown", UserIDs: []string{user}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: tc.role, UserID: tc.userID})
			require.Equal(t, tc.want, CanUseAgent(ctx, &types.CustomAgent{TenantID: 7, UseAccess: tc.policy}))
		})
	}
}

func TestAgentUseAccessDistinguishesFullAndScopedKeys(t *testing.T) {
	agent := &types.CustomAgent{TenantID: 7, UseAccess: &types.AgentUseAccess{Mode: "restricted"}}
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	for _, full := range []bool{false, true} {
		keyCtx := types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{FullAccess: full})
		require.Equal(t, full, CanUseAgent(keyCtx, agent))
	}
}

func TestAgentUseAccessRejectsCompatibilityAdmin(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	ctx = context.WithValue(ctx, types.TenantRoleTrustedContextKey, false)
	agent := &types.CustomAgent{TenantID: 7, UseAccess: &types.AgentUseAccess{Mode: "restricted"}}
	require.False(t, CanUseAgent(ctx, agent))
	require.True(t, CanUseAgent(types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{FullAccess: true}), agent))
}
