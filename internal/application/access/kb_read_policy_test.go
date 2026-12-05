package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

const readPolicyUser = "11111111-1111-4111-8111-111111111111"

func TestKBReadPolicyRestrictsSameWorkspaceReadsWithoutGrantingWrites(t *testing.T) {
	for _, tc := range []struct {
		name    string
		role    types.TenantRole
		user    string
		creator string
		policy  *types.KBReadAccess
		allowed bool
	}{
		{name: "legacy", role: types.TenantRoleViewer, allowed: true},
		{
			name: "unlisted", role: types.TenantRoleContributor, user: readPolicyUser,
			policy: &types.KBReadAccess{Mode: "restricted"},
		},
		{
			name: "selected user", role: types.TenantRoleViewer, user: readPolicyUser,
			policy: &types.KBReadAccess{Mode: "restricted", UserIDs: []string{readPolicyUser}}, allowed: true,
		},
		{
			name: "selected role", role: types.TenantRoleViewer, user: readPolicyUser,
			policy:  &types.KBReadAccess{Mode: "restricted", Roles: []types.TenantRole{types.TenantRoleViewer}},
			allowed: true,
		},
		{
			name: "channel is not member", role: types.TenantRoleViewer, user: "embed_visitor:7:visitor",
			policy: &types.KBReadAccess{Mode: "restricted", Roles: []types.TenantRole{types.TenantRoleViewer}},
		},
		{
			name: "creator", role: types.TenantRoleContributor, user: readPolicyUser, creator: readPolicyUser,
			policy: &types.KBReadAccess{Mode: "restricted"}, allowed: true,
		},
		{name: "admin", role: types.TenantRoleAdmin, policy: &types.KBReadAccess{Mode: "restricted"}, allowed: true},
		{
			name: "unknown mode", role: types.TenantRoleViewer, user: readPolicyUser,
			policy: &types.KBReadAccess{Mode: "unknown", UserIDs: []string{readPolicyUser}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := types.Caller{TenantID: 7, UserID: tc.user, Role: tc.role}
			ctx := types.WithCaller(context.Background(), caller)
			kb := &types.KnowledgeBase{ID: "kb", TenantID: 7, CreatorID: tc.creator, ReadAccess: tc.policy}
			grant, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, nil, nil)
			if !tc.allowed {
				require.ErrorIs(t, err, ErrNotFound)
				require.Nil(t, grant)
				require.Error(t, AuthorizeKBAccess(ctx, nil, []*types.KnowledgeBase{kb}))
				return
			}
			require.NoError(t, err)
			require.NoError(t, AuthorizeKBAccess(ctx, nil, []*types.KnowledgeBase{kb}))
			require.False(t, HasKBGrant(grant.WithGrant(ctx), kb.ID, kb.TenantID, types.OrgRoleEditor))
		})
	}
}

type policyLookup struct {
	kb    *types.KnowledgeBase
	err   error
	calls int
}

func (l *policyLookup) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	l.calls++
	return l.kb, l.err
}

func TestKBReadPolicyLookupProtectsDocumentAndChunkIDs(t *testing.T) {
	caller := types.Caller{TenantID: 7, UserID: readPolicyUser, Role: types.TenantRoleViewer}
	ctx := types.WithCaller(context.Background(), caller)
	lookup := &policyLookup{kb: &types.KnowledgeBase{
		ID: "kb", TenantID: 7,
		ReadAccess: &types.KBReadAccess{Mode: "restricted"},
	}}
	permissions := NewKBPermissions(ctx, nil, lookup)
	for range 2 {
		allowed, err := permissions.Check("kb", 7, types.OrgRoleViewer)
		require.NoError(t, err)
		require.False(t, allowed)
	}
	require.Equal(t, 1, lookup.calls)
	lookup.err = errors.New("database unavailable")
	allowed, err := NewKBPermissions(ctx, nil, lookup).Check("kb", 7, types.OrgRoleViewer)
	require.Error(t, err)
	require.False(t, allowed)
}

func TestKBReadPolicyPreservesExactPublishedAgentScope(t *testing.T) {
	caller := types.Caller{TenantID: 7, UserID: readPolicyUser, Role: types.TenantRoleViewer}
	ctx := types.WithCaller(context.Background(), caller)
	ctx = WithSharedAgent(ctx, &types.CustomAgent{TenantID: 7, Config: types.CustomAgentConfig{
		KBSelectionMode: "selected", KnowledgeBases: []string{"bound"},
	}})
	for _, id := range []string{"bound", "other"} {
		kb := &types.KnowledgeBase{ID: id, TenantID: 7, ReadAccess: &types.KBReadAccess{Mode: "restricted"}}
		allowed, err := NewKBPermissions(ctx, nil).CheckKnowledgeBase(kb, types.OrgRoleViewer)
		require.NoError(t, err)
		require.Equal(t, id == "bound", allowed)
	}
}

func TestKBReadPolicyRejectsCompatibilityAdminAndCapsReadGrants(t *testing.T) {
	for _, role := range []types.TenantRole{types.TenantRoleViewer, types.TenantRoleContributor} {
		caller := types.Caller{TenantID: 7, UserID: readPolicyUser, Role: role}
		ctx := types.WithCaller(context.Background(), caller)
		kb := &types.KnowledgeBase{ID: "kb", TenantID: 7, ReadAccess: &types.KBReadAccess{
			Mode: "restricted", UserIDs: []string{readPolicyUser},
		}}
		grant, err := ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleViewer, nil, nil)
		require.NoError(t, err)
		require.Equal(t, types.OrgRoleViewer, grant.Permission)
		_, err = ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleEditor, nil, nil)
		require.ErrorIs(t, err, ErrForbidden, "a read allowlist must not grant editing")
		kb.CreatorID = readPolicyUser
		_, err = ResolveKB(ctx, KBRequest{Caller: caller}, kb, types.OrgRoleEditor, nil, nil)
		if role == types.TenantRoleContributor {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, ErrForbidden, "a demoted creator remains read-only")
		}
	}
	caller := types.Caller{TenantID: 7, UserID: readPolicyUser, Role: types.TenantRoleAdmin}
	ctx := context.WithValue(types.WithCaller(context.Background(), caller), types.TenantRoleTrustedContextKey, false)
	kb := &types.KnowledgeBase{
		ID: "kb", TenantID: 7, CreatorID: readPolicyUser,
		ReadAccess: &types.KBReadAccess{Mode: "restricted", UserIDs: []string{readPolicyUser}},
	}
	require.False(t, CanReadOwnedKB(ctx, caller, kb), "removed members cannot use a compatibility role")
}
