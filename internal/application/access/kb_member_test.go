package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// fakeKBMemberLookup is a table-driven stub of the production KBMemberLookup.
// Records call counts so tests can assert the request-local caches and the
// "tenant-visibility resolution performs zero extra queries" invariant.
type fakeKBMemberLookup struct {
	acls        map[string]*types.KBAccessRecord
	roles       map[string]types.OrgMemberRole
	memberKBIDs []string
	aclErr      error
	roleErr     error
	aclCalls    int
	roleCalls   int
}

func (f *fakeKBMemberLookup) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	f.aclCalls++
	if f.aclErr != nil {
		return nil, f.aclErr
	}
	if acl, ok := f.acls[kbID]; ok {
		return acl, nil
	}
	return nil, ErrNotFound
}

func (f *fakeKBMemberLookup) MemberRole(
	_ context.Context, kbID, userID string,
) (types.OrgMemberRole, error) {
	f.roleCalls++
	if f.roleErr != nil {
		return "", f.roleErr
	}
	return f.roles[kbID+"|"+userID], nil
}

func (f *fakeKBMemberLookup) MemberKBIDs(
	_ context.Context, _ uint64, _ string,
) ([]string, error) {
	return f.memberKBIDs, nil
}

func kbACLCallerContext(tenantID uint64, userID string, role types.TenantRole) context.Context {
	return types.WithCaller(context.Background(), types.Caller{
		TenantID: tenantID, UserID: userID, Role: role,
	})
}

// TestResolveKBSameTenantVisibilityMatrix locks the design §5.3 resolution
// order for the same-tenant branch: workspace Admin/creator overrides, member
// effective role capped by the workspace role, non-members 404, and
// tenant-visibility KBs unchanged (Admin, zero ACL queries for loaded rows).
func TestResolveKBSameTenantVisibilityMatrix(t *testing.T) {
	for _, tt := range []struct {
		name        string
		visibility  types.KBVisibility
		loaded      bool
		creatorID   string
		callerID    string
		callerRole  types.TenantRole
		storedRole  types.OrgMemberRole
		required    types.OrgMemberRole
		want        types.OrgMemberRole
		wantErr     error
		wantACLCall int
	}{
		{
			name: "tenant KB loaded contributor reads", visibility: types.KBVisibilityTenant, loaded: true,
			callerID: "user", callerRole: types.TenantRoleContributor, required: types.OrgRoleViewer,
			want: types.OrgRoleAdmin, wantACLCall: 0,
		},
		{
			name: "tenant KB loaded admin keeps Admin for every read", visibility: types.KBVisibilityTenant, loaded: true, //nolint:lll
			callerID: "user", callerRole: types.TenantRoleViewer, required: types.OrgRoleAdmin,
			want: types.OrgRoleAdmin, wantACLCall: 0,
		},
		{
			name: "bare row uses authoritative lookup", visibility: types.KBVisibilityTenant, loaded: false,
			callerID: "user", callerRole: types.TenantRoleContributor, required: types.OrgRoleViewer,
			want: types.OrgRoleAdmin, wantACLCall: 1,
		},
		{
			name: "members creator contributor is Admin", visibility: types.KBVisibilityMembers, loaded: true,
			creatorID: "owner", callerID: "owner", callerRole: types.TenantRoleContributor,
			required: types.OrgRoleViewer, want: types.OrgRoleAdmin, wantACLCall: 0,
		},
		{
			name: "members creator demoted to viewer stays Admin", visibility: types.KBVisibilityMembers, loaded: true,
			creatorID: "owner", callerID: "owner", callerRole: types.TenantRoleViewer,
			required: types.OrgRoleViewer, want: types.OrgRoleAdmin, wantACLCall: 0,
		},
		{
			name: "members workspace admin overrides", visibility: types.KBVisibilityMembers, loaded: true,
			creatorID: "owner", callerID: "admin", callerRole: types.TenantRoleAdmin,
			required: types.OrgRoleAdmin, want: types.OrgRoleAdmin, wantACLCall: 0,
		},
		{
			name: "members contributor editor keeps editor", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "user", callerRole: types.TenantRoleContributor, storedRole: types.OrgRoleEditor,
			required: types.OrgRoleEditor, want: types.OrgRoleEditor, wantACLCall: 0,
		},
		{
			name: "members contributor KB admin capped to editor", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "user", callerRole: types.TenantRoleContributor, storedRole: types.OrgRoleAdmin,
			required: types.OrgRoleEditor, want: types.OrgRoleEditor, wantACLCall: 0,
		},
		{
			name: "members contributor viewer member reads", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "user", callerRole: types.TenantRoleContributor, storedRole: types.OrgRoleViewer,
			required: types.OrgRoleViewer, want: types.OrgRoleViewer, wantACLCall: 0,
		},
		{
			name: "members tenant viewer KB admin capped to viewer", visibility: types.KBVisibilityMembers, loaded: true, //nolint:lll
			callerID: "user", callerRole: types.TenantRoleViewer, storedRole: types.OrgRoleAdmin,
			required: types.OrgRoleViewer, want: types.OrgRoleViewer, wantACLCall: 0,
		},
		{
			name: "members tenant viewer cannot write", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "user", callerRole: types.TenantRoleViewer, storedRole: types.OrgRoleAdmin,
			required: types.OrgRoleEditor, wantErr: ErrForbidden, wantACLCall: 0,
		},
		{
			name: "members viewer member cannot write", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "user", callerRole: types.TenantRoleContributor, storedRole: types.OrgRoleViewer,
			required: types.OrgRoleEditor, wantErr: ErrForbidden, wantACLCall: 0,
		},
		{
			name: "members non-member contributor is not found", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "stranger", callerRole: types.TenantRoleContributor,
			required: types.OrgRoleViewer, wantErr: ErrNotFound, wantACLCall: 0,
		},
		{
			name: "members non-member tenant viewer is not found", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "stranger", callerRole: types.TenantRoleViewer,
			required: types.OrgRoleViewer, wantErr: ErrNotFound, wantACLCall: 0,
		},
		{
			name: "members synthetic principal cannot be a member", visibility: types.KBVisibilityMembers, loaded: true,
			callerID: "system-7", callerRole: types.TenantRoleViewer, storedRole: types.OrgRoleEditor,
			required: types.OrgRoleViewer, wantErr: ErrNotFound, wantACLCall: 0,
		},
		{
			name: "members bare row loads visibility from lookup", loaded: false,
			callerID: "stranger", callerRole: types.TenantRoleContributor,
			required: types.OrgRoleViewer, wantErr: ErrNotFound, wantACLCall: 1,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			aclVisibility := tt.visibility
			if aclVisibility == "" {
				aclVisibility = types.KBVisibilityMembers
			}
			members := &fakeKBMemberLookup{
				acls: map[string]*types.KBAccessRecord{
					"kb": {ID: "kb", TenantID: 1, CreatorID: tt.creatorID, Visibility: aclVisibility},
				},
				roles: map[string]types.OrgMemberRole{
					"kb|" + tt.callerID: tt.storedRole,
				},
			}
			kb := &types.KnowledgeBase{ID: "kb", TenantID: 1, CreatorID: tt.creatorID}
			if tt.loaded {
				kb.Visibility = tt.visibility
				kb.ACLLoaded = true
			}
			request := KBRequest{Caller: types.Caller{TenantID: 1, UserID: tt.callerID, Role: tt.callerRole}}
			grant, err := ResolveKB(context.Background(), request, kb, tt.required, nil, nil, members)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Nil(t, grant)
			} else {
				require.NoError(t, err)
				require.Equal(t, tt.want, grant.Permission)
				require.Equal(t, uint64(1), grant.EffectiveTenantID)
			}
			require.Equal(t, tt.wantACLCall, members.aclCalls,
				"authoritative ACL lookups must be avoided for loaded tenant rows")
		})
	}
}

// TestResolveKBMembersOnlyOnSharedSurfaces asserts D10 at the authorization
// layer: organization shares and shared-agent grants never expose a members
// KB, while tenant KBs keep their previous behaviour.
func TestResolveKBMembersOnlyOnSharedSurfaces(t *testing.T) {
	for _, tt := range []struct {
		name       string
		visibility types.KBVisibility
		aclErr     error
		share      bool
		agentID    string
		want       types.OrgMemberRole
		wantErr    error
		wantAnyErr bool
	}{
		{name: "tenant KB via organization share", visibility: types.KBVisibilityTenant, share: true, want: types.OrgRoleViewer},         //nolint:lll
		{name: "members KB via organization share denied", visibility: types.KBVisibilityMembers, share: true, wantErr: ErrForbidden},    //nolint:lll
		{name: "tenant KB via shared agent all", visibility: types.KBVisibilityTenant, agentID: "agent", want: types.OrgRoleViewer},      //nolint:lll
		{name: "members KB via shared agent all denied", visibility: types.KBVisibilityMembers, agentID: "agent", wantErr: ErrForbidden}, //nolint:lll
		{name: "members KB via implicit shared agent denied", visibility: types.KBVisibilityMembers, wantErr: ErrForbidden},              //nolint:lll
		{
			name: "ACL lookup failure fails closed", visibility: types.KBVisibilityTenant,
			aclErr: errors.New("db down"), share: true, wantAnyErr: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			members := &fakeKBMemberLookup{
				acls: map[string]*types.KBAccessRecord{
					"kb": {ID: "kb", TenantID: 2, Visibility: tt.visibility},
				},
				aclErr: tt.aclErr,
			}
			var shares KBShareLookup = &shareLookup{permission: types.OrgRoleViewer}
			var agents AgentShareLookup = &agentLookup{
				any:   tt.agentID == "",
				agent: &types.CustomAgent{TenantID: 2, Config: types.CustomAgentConfig{KBSelectionMode: "all"}},
			}
			request := KBRequest{
				Caller:  types.Caller{TenantID: 1, UserID: "user", Role: types.TenantRoleContributor},
				AgentID: tt.agentID,
			}
			if tt.share {
				agents = nil
			} else {
				shares = nil
			}
			kb := &types.KnowledgeBase{ID: "kb", TenantID: 2}
			grant, err := ResolveKB(context.Background(), request, kb, types.OrgRoleViewer, shares, agents, members)
			if tt.wantAnyErr {
				require.Error(t, err)
				require.Nil(t, grant)
				return
			}
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.Nil(t, grant)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, grant.Permission)
		})
	}
}

func TestTenantCapMatrix(t *testing.T) {
	for _, tt := range []struct {
		name     string
		kbRole   types.OrgMemberRole
		tenant   types.TenantRole
		expected types.OrgMemberRole
	}{
		{name: "worker keeps viewer", kbRole: types.OrgRoleViewer, tenant: types.TenantRoleContributor, expected: types.OrgRoleViewer},               //nolint:lll
		{name: "editor keeps editor", kbRole: types.OrgRoleEditor, tenant: types.TenantRoleContributor, expected: types.OrgRoleEditor},               //nolint:lll
		{name: "contributor admin capped to editor", kbRole: types.OrgRoleAdmin, tenant: types.TenantRoleContributor, expected: types.OrgRoleEditor}, //nolint:lll
		{name: "viewer any role capped to viewer", kbRole: types.OrgRoleAdmin, tenant: types.TenantRoleViewer, expected: types.OrgRoleViewer},        //nolint:lll
		{name: "admin keeps admin", kbRole: types.OrgRoleAdmin, tenant: types.TenantRoleAdmin, expected: types.OrgRoleAdmin},                         //nolint:lll
		{name: "owner keeps admin", kbRole: types.OrgRoleAdmin, tenant: types.TenantRoleOwner, expected: types.OrgRoleAdmin},                         //nolint:lll
		{name: "empty stored role is no role", kbRole: "", tenant: types.TenantRoleOwner, expected: ""},
		{name: "invalid tenant role is no role", kbRole: types.OrgRoleAdmin, tenant: "guest", expected: ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, TenantCap(tt.kbRole, tt.tenant))
		})
	}
}

func TestMembersOnlyKBHelpersFailClosed(t *testing.T) {
	members := &fakeKBMemberLookup{acls: map[string]*types.KBAccessRecord{
		"tenant-kb":  {ID: "tenant-kb", TenantID: 1, Visibility: types.KBVisibilityTenant},
		"members-kb": {ID: "members-kb", TenantID: 1, Visibility: types.KBVisibilityMembers},
	}}
	membersOnly, err := MembersOnlyKB(context.Background(), members, "members-kb")
	require.NoError(t, err)
	require.True(t, membersOnly)
	membersOnly, err = MembersOnlyKB(context.Background(), members, "tenant-kb")
	require.NoError(t, err)
	require.False(t, membersOnly)

	filtered, err := FilterMembersOnlyKBs(context.Background(), members, []string{"tenant-kb", "members-kb"})
	require.NoError(t, err)
	require.Equal(t, []string{"tenant-kb"}, filtered)

	_, err = MembersOnlyKB(context.Background(), nil, "members-kb")
	require.ErrorIs(t, err, ErrKBACLUnavailable)
	_, err = MembersOnlyKB(context.Background(), &fakeKBMemberLookup{aclErr: errors.New("db down")}, "kb")
	require.Error(t, err)
	_, err = MembersOnlyKB(
		context.Background(),
		&fakeKBMemberLookup{acls: map[string]*types.KBAccessRecord{"kb": {ID: "kb", Visibility: "bogus"}}},
		"kb",
	)
	require.ErrorIs(t, err, ErrKBACLUnavailable)
}

// TestKBPermissionsCheckVisibilityMatrix covers the batch read check used by
// search paths: same-tenant tenant KBs keep the pre-ACL behaviour exactly,
// members KBs require an effective membership, and the per-operation caches
// prevent repeated ACL/role queries.
func TestKBPermissionsCheckVisibilityMatrix(t *testing.T) {
	newPermissions := func(
		caller types.Caller, visibility types.KBVisibility, stored types.OrgMemberRole,
	) (*KBPermissions, *fakeKBMemberLookup) {
		ctx := types.WithCaller(context.Background(), caller)
		members := &fakeKBMemberLookup{
			acls: map[string]*types.KBAccessRecord{
				"kb": {ID: "kb", TenantID: 1, Visibility: visibility},
			},
			roles: map[string]types.OrgMemberRole{"kb|" + caller.UserID: stored},
		}
		return NewKBPermissions(ctx, nil, members), members
	}

	t.Run("tenant KB read passes and writes still need a grant", func(t *testing.T) {
		permissions, members := newPermissions(
			types.Caller{TenantID: 1, UserID: "user", Role: types.TenantRoleContributor},
			types.KBVisibilityTenant, "",
		)
		allowed, err := permissions.Check("kb", 1, types.OrgRoleViewer)
		require.NoError(t, err)
		require.True(t, allowed)
		allowed, err = permissions.Check("kb", 1, types.OrgRoleEditor)
		require.NoError(t, err)
		require.False(t, allowed)
		require.Equal(t, 1, members.aclCalls, "one ACL lookup per operation for a tenant KB")
	})

	t.Run("members creator can read and write", func(t *testing.T) {
		ctx := types.WithCaller(context.Background(), types.Caller{
			TenantID: 1, UserID: "owner", Role: types.TenantRoleContributor,
		})
		members := &fakeKBMemberLookup{
			acls: map[string]*types.KBAccessRecord{
				"kb": {ID: "kb", TenantID: 1, CreatorID: "owner", Visibility: types.KBVisibilityMembers},
			},
		}
		permissions := NewKBPermissions(ctx, nil, members)
		for _, required := range []types.OrgMemberRole{types.OrgRoleViewer, types.OrgRoleEditor, types.OrgRoleAdmin} {
			allowed, err := permissions.Check("kb", 1, required)
			require.NoError(t, err)
			require.True(t, allowed, "creator override grants %s", required)
		}
	})

	t.Run("members editor member cannot read without membership role", func(t *testing.T) {
		permissions, members := newPermissions(
			types.Caller{TenantID: 1, UserID: "editor", Role: types.TenantRoleContributor},
			types.KBVisibilityMembers, types.OrgRoleEditor,
		)
		allowed, err := permissions.Check("kb", 1, types.OrgRoleEditor)
		require.NoError(t, err)
		require.True(t, allowed)
		allowed, err = permissions.Check("kb", 1, types.OrgRoleAdmin)
		require.NoError(t, err)
		require.False(t, allowed)
		require.Equal(t, 1, members.roleCalls, "effective role is computed once per operation")
	})

	t.Run("members non-member is denied", func(t *testing.T) {
		permissions, _ := newPermissions(
			types.Caller{TenantID: 1, UserID: "stranger", Role: types.TenantRoleContributor},
			types.KBVisibilityMembers, "",
		)
		allowed, err := permissions.Check("kb", 1, types.OrgRoleViewer)
		require.NoError(t, err)
		require.False(t, allowed)
	})

	t.Run("ACL lookup failure is returned", func(t *testing.T) {
		permissions, members := newPermissions(
			types.Caller{TenantID: 1, UserID: "user", Role: types.TenantRoleContributor},
			types.KBVisibilityTenant, "",
		)
		members.aclErr = errors.New("db down")
		allowed, err := permissions.Check("kb", 1, types.OrgRoleViewer)
		require.Error(t, err)
		require.False(t, allowed)
	})

	t.Run("cross-tenant checks keep the organization path", func(t *testing.T) {
		ctx := types.WithCaller(context.Background(), types.Caller{
			TenantID: 2, UserID: "user", Role: types.TenantRoleContributor,
		})
		members := &fakeKBMemberLookup{}
		permissions := NewKBPermissions(ctx, &shareLookup{permission: types.OrgRoleViewer}, members)
		allowed, err := permissions.Check("kb", 1, types.OrgRoleViewer)
		require.NoError(t, err)
		require.True(t, allowed)
		require.Zero(t, members.aclCalls, "cross-tenant checks do not consult the same-tenant ACL")
	})
}

// TestHasKBGrantSharedAgentMembersOnly covers the agent-grant authorization
// surface (HasKBGrant): members-only KBs are rejected and the visibility probe
// is cached across documents of the same KB.
func TestHasKBGrantSharedAgentMembersOnly(t *testing.T) {
	agent := &types.CustomAgent{
		TenantID: 2,
		Config:   types.CustomAgentConfig{KBSelectionMode: "all"},
	}
	for _, tt := range []struct {
		name       string
		visibility types.KBVisibility
		aclErr     error
		want       bool
	}{
		{name: "tenant KB grant passes", visibility: types.KBVisibilityTenant, want: true},
		{name: "members KB grant denied", visibility: types.KBVisibilityMembers, want: false},
		{name: "lookup failure fails closed", visibility: types.KBVisibilityTenant, aclErr: errors.New("db down"), want: false}, //nolint:lll
	} {
		t.Run(tt.name, func(t *testing.T) {
			members := &fakeKBMemberLookup{
				acls: map[string]*types.KBAccessRecord{
					"kb": {ID: "kb", TenantID: 2, Visibility: tt.visibility},
				},
				aclErr: tt.aclErr,
			}
			ctx := WithSharedAgent(kbACLCallerContext(1, "user", types.TenantRoleContributor), agent, members)
			require.Equal(t, tt.want, HasKBGrant(ctx, "kb", 2, types.OrgRoleViewer))
			// A second document from the same KB must not repeat the query.
			require.Equal(t, tt.want, HasKBGrant(ctx, "kb", 2, types.OrgRoleViewer))
			require.Equal(t, 1, members.aclCalls)
		})
	}

	// The explicit grant branch is unaffected by the ACL lookup.
	base := kbACLCallerContext(1, "user", types.TenantRoleContributor)
	grant := &KBAccess{
		Caller:            types.CallerFromContext(base),
		KnowledgeBase:     &types.KnowledgeBase{ID: "kb", TenantID: 2},
		EffectiveTenantID: 2,
		Permission:        types.OrgRoleViewer,
	}
	require.True(t, HasKBGrant(grant.WithGrant(base), "kb", 2, types.OrgRoleViewer))
}
