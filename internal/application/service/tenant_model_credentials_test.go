package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/providers"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type modelCredentialTenants struct {
	interfaces.TenantRepository
	owner *types.Tenant
	calls []uint64
}

func (r *modelCredentialTenants) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	r.calls = append(r.calls, id)
	return r.owner, nil
}

func TestSharedChatModelCredentialsUseModelTenant(t *testing.T) {
	owner := &types.Tenant{ID: 1, Credentials: &types.CredentialsConfig{
		WeKnoraCloud: &types.WeKnoraCloudCredentials{AppID: "owner-app", AppSecret: "owner-secret"},
	}}
	caller := &types.Tenant{ID: 2, Credentials: &types.CredentialsConfig{
		WeKnoraCloud: &types.WeKnoraCloudCredentials{AppID: "caller-app", AppSecret: "caller-secret"},
	}}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, caller)
	repo := &modelCredentialTenants{owner: owner}
	svc := &modelService{tenantService: &tenantService{repo: repo}}
	params := &types.ModelParameters{Provider: providers.WeKnoraCloudID}

	appID, secret := svc.resolveWeKnoraCloudCredentials(ctx, params)
	require.Equal(t, "caller-app", appID)
	require.Equal(t, "caller-secret", secret)
	require.Empty(t, repo.calls, "same-tenant credentials use middleware cache")

	appID, secret = svc.resolveWeKnoraCloudCredentials(types.WithExecutionTenant(ctx, 1), params)
	require.Equal(t, "owner-app", appID)
	require.Equal(t, "owner-secret", secret)
	require.Equal(t, []uint64{1}, repo.calls)
	require.Equal(t, uint64(2), types.MustTenantIDFromContext(ctx))
}

func TestSharedChatCredentialsRejectMissingOrMismatchedTenantContext(t *testing.T) {
	owner := &types.Tenant{ID: 1, Credentials: &types.CredentialsConfig{
		WeKnoraCloud: &types.WeKnoraCloudCredentials{AppID: "owner", AppSecret: "synthetic-owner"},
	}}
	caller := &types.Tenant{ID: 2, Credentials: &types.CredentialsConfig{
		WeKnoraCloud: &types.WeKnoraCloudCredentials{AppID: "caller", AppSecret: "synthetic-caller"},
	}}
	repo := &modelCredentialTenants{owner: owner}
	svc := &tenantService{repo: repo}
	ctx := context.WithValue(t.Context(), types.TenantInfoContextKey, caller)
	require.Nil(t, svc.GetWeKnoraCloudCredentials(ctx), "cached identity alone cannot select credentials")
	require.Empty(t, repo.calls)
	ctx = types.WithExecutionTenant(ctx, 3)
	require.Nil(t, svc.GetWeKnoraCloudCredentials(ctx), "wrong tenant returned by loader cannot supply a key")
	require.Equal(t, []uint64{3}, repo.calls)
	require.Equal(t, uint64(2), caller.ID, "lookup must not rewrite the cached caller")
	ctx = context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, (*types.Tenant)(nil))
	require.Same(t, owner.Credentials.GetWeKnoraCloud(), svc.GetWeKnoraCloudCredentials(ctx))
}
