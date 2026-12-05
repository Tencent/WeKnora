package service

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type useAccessAgentRepo struct {
	interfaces.CustomAgentRepository
	agent *types.CustomAgent
	err   error
	sets  int
}

func (r *useAccessAgentRepo) GetAgentByID(context.Context, string, uint64) (*types.CustomAgent, error) {
	return r.agent, r.err
}

func (r *useAccessAgentRepo) ListAgentsByTenantID(context.Context, uint64) ([]*types.CustomAgent, error) {
	return []*types.CustomAgent{r.agent}, r.err
}

func (r *useAccessAgentRepo) SetAgentUseAccess(context.Context, uint64, string, *types.AgentUseAccess) error {
	r.sets++
	return nil
}

func TestAgentUseAccessFiltersListDetailsAndObservesRevocation(t *testing.T) {
	const user = "11111111-1111-4111-8111-111111111111"
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, UserID: user, Role: types.TenantRoleViewer})
	ctx = context.WithValue(ctx, types.TenantIDContextKey, uint64(7))
	r := &useAccessAgentRepo{agent: &types.CustomAgent{
		ID: "restricted", TenantID: 7,
		UseAccess: &types.AgentUseAccess{Mode: "restricted"},
	}}
	svc := &customAgentService{repo: r}
	_, err := svc.GetAgentByID(ctx, "restricted")
	require.ErrorIs(t, err, ErrAgentNotFound)
	list, err := svc.ListAgents(ctx)
	require.NoError(t, err)
	for _, item := range list {
		require.NotEqual(t, "restricted", item.ID)
	}
	r.agent.UseAccess.UserIDs = []string{user}
	_, err = svc.GetAgentByID(ctx, "restricted")
	require.NoError(t, err)
	list, err = svc.ListAgents(ctx)
	require.NoError(t, err)
	found := false
	for _, item := range list {
		found = found || item.ID == "restricted"
	}
	require.True(t, found)
	r.agent.UseAccess.UserIDs = nil
	_, err = svc.GetAgentByID(ctx, "restricted")
	require.ErrorIs(t, err, ErrAgentNotFound, "the next request observes revocation")
}

func TestAgentUseAccessBuiltinLookupDoesNotBypassPolicyOnDatabaseFailure(t *testing.T) {
	require.NoError(t, types.LoadBuiltinAgentsConfig(filepath.Join("..", "..", "..", "config")))
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	failure := errors.New("database unavailable")
	svc := &customAgentService{repo: &useAccessAgentRepo{err: failure}}
	_, err := svc.GetAgentByID(ctx, types.BuiltinSmartReasoningID)
	require.ErrorIs(t, err, failure)
	svc.repo = &useAccessAgentRepo{err: repository.ErrCustomAgentNotFound}
	agent, err := svc.GetAgentByID(ctx, types.BuiltinSmartReasoningID)
	require.NoError(t, err)
	require.NotNil(t, agent)
}

func TestAgentUseAccessOnlyAdministratorsCanChangePolicy(t *testing.T) {
	roles := []types.TenantRole{types.TenantRoleViewer, types.TenantRoleContributor, types.TenantRoleAdmin}
	for _, role := range roles {
		r := &useAccessAgentRepo{}
		ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: role})
		err := (&customAgentService{repo: r}).SetAgentUseAccess(ctx, "agent", &types.AgentUseAccess{Mode: "restricted"})
		if role == types.TenantRoleAdmin {
			require.NoError(t, err)
			require.Equal(t, 1, r.sets)
		} else {
			require.Error(t, err)
			require.Zero(t, r.sets)
		}
	}
}

func TestAgentUseAccessChangesRejectCompatibilityAdmin(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	ctx = context.WithValue(ctx, types.TenantRoleTrustedContextKey, false)
	r := &useAccessAgentRepo{}
	require.Error(t, (&customAgentService{repo: r}).SetAgentUseAccess(
		ctx, "agent", &types.AgentUseAccess{Mode: "restricted"}))
	require.Zero(t, r.sets)
}
