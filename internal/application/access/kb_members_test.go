package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type testMemberPolicy struct {
	shareLookup
	scoped bool
	role   types.OrgMemberRole
	err    error
}

func (p *testMemberPolicy) CheckMemberKB(context.Context, string, types.Caller) (types.OrgMemberRole, bool, error) {
	return p.role, p.scoped, p.err
}

func TestKBMemberPolicyDeniesLegacyAndBorrowedGrants(t *testing.T) {
	ctx := callerContext()
	caller := types.CallerFromContext(ctx)
	kb := &types.KnowledgeBase{ID: "member-kb", TenantID: caller.TenantID}
	legacy, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, nil, nil)
	require.NoError(t, err)
	policy := &testMemberPolicy{shareLookup: shareLookup{permission: types.OrgRoleEditor}, scoped: true}
	ctx = WithKBMemberPolicyLookup(legacy.Context(ctx), policy)
	agent := &types.CustomAgent{TenantID: kb.TenantID, Config: types.CustomAgentConfig{KBSelectionMode: "all"}}
	detached := logger.CloneContext(WithSharedAgent(ctx, agent))

	_, err = ResolveKB(detached, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, policy, nil)
	require.ErrorIs(t, err, ErrForbidden)
	allowed, err := NewKBPermissions(detached, nil).Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
	require.NoError(t, err)
	require.False(t, allowed)
	require.False(t, HasKBGrant(detached, kb.ID, kb.TenantID, types.OrgRoleViewer))
	allowed, err = NewKBSharePermissions(detached, policy, caller.TenantID, caller.Role).Check(kb.ID, types.OrgRoleViewer)
	require.NoError(t, err)
	require.False(t, allowed)

	policy.err = errors.New("policy unavailable")
	_, err = ResolveKB(detached, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, nil, nil)
	require.ErrorIs(t, err, policy.err)
	allowed, err = NewKBPermissions(detached, nil).Check(kb.ID, kb.TenantID, types.OrgRoleViewer)
	require.ErrorIs(t, err, policy.err)
	require.False(t, allowed)
	require.False(t, HasKBGrant(detached, kb.ID, kb.TenantID, types.OrgRoleViewer))
}

func TestKBMemberPolicyPreservesOperationAndRechecksGrant(t *testing.T) {
	ctx := callerContext()
	caller := types.CallerFromContext(ctx)
	kb := &types.KnowledgeBase{ID: "member-kb", TenantID: 2, MemberSharingEnabled: true}
	_, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, nil, nil)
	require.ErrorIs(t, err, ErrForbidden)

	policy := &testMemberPolicy{scoped: true, role: types.OrgRoleEditor}
	for _, required := range []types.OrgMemberRole{types.OrgRoleViewer, types.OrgRoleEditor} {
		grant, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, required, policy, nil)
		require.NoError(t, err)
		require.True(t, grant.MemberScoped)
		require.Equal(t, types.OrgRoleEditor, grant.Permission)
		detached := logger.CloneContext(grant.Context(ctx))
		require.True(t, HasKBGrant(detached, kb.ID, kb.TenantID, types.OrgRoleViewer))
		require.Equal(t, required == types.OrgRoleEditor, RequireKBWrite(detached, kb) == nil)
		policy.role = ""
		require.False(t, HasKBGrant(detached, kb.ID, kb.TenantID, types.OrgRoleViewer))
		policy.role = types.OrgRoleEditor
	}
	policy.role = types.OrgRoleAdmin
	grant, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleEditor, policy, nil)
	require.NoError(t, err)
	require.True(t, grant.MemberScoped)
	require.Equal(t, types.OrgRoleAdmin, grant.Permission)
}
