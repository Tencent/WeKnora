package access

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// listFilterMembers is a KBMemberLookup stub with call counters, so the list
// filter tests can assert both the §5.6 decision and its query budget.
type listFilterMembers struct {
	acls        map[string]*types.KBAccessRecord
	aclErrs     map[string]error
	roles       map[string]types.OrgMemberRole
	memberKBIDs map[string][]string
	memberErr   error

	loadCalls   int
	roleCalls   int
	memberCalls int
}

func (m *listFilterMembers) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	m.loadCalls++
	if err := m.aclErrs[kbID]; err != nil {
		return nil, err
	}
	return m.acls[kbID], nil
}

func (m *listFilterMembers) MemberRole(_ context.Context, kbID, _ string) (types.OrgMemberRole, error) {
	m.roleCalls++
	return m.roles[kbID], nil
}

func (m *listFilterMembers) MemberKBIDs(_ context.Context, _ uint64, _ string) ([]string, error) {
	m.memberCalls++
	if m.memberErr != nil {
		return nil, m.memberErr
	}
	var ids []string
	for id := range m.memberKBIDs {
		ids = append(ids, id)
	}
	return ids, nil
}

func listFilterKB(id string, visibility types.KBVisibility) *types.KnowledgeBase {
	return &types.KnowledgeBase{ID: id, TenantID: 7, Visibility: visibility, ACLLoaded: true}
}

func listFilterContext(caller types.Caller, opts ...func(context.Context) context.Context) context.Context {
	ctx := types.WithCaller(context.Background(), caller)
	for _, opt := range opts {
		ctx = opt(ctx)
	}
	return ctx
}

func listFilterIDs(kbs []*types.KnowledgeBase) []string {
	ids := make([]string, 0, len(kbs))
	for _, kb := range kbs {
		ids = append(ids, kb.ID)
	}
	return ids
}

func TestFilterReadableKnowledgeBasesByCallerRelationship(t *testing.T) {
	const tenant = uint64(7)
	tests := []struct {
		name   string
		caller types.Caller
		ctx    []func(context.Context) context.Context
		member *listFilterMembers
		want   []string
	}{
		{
			name:   "tenant admin keeps members KBs",
			caller: types.Caller{TenantID: tenant, UserID: "admin", Role: types.TenantRoleAdmin},
			member: &listFilterMembers{},
			want:   []string{"tenant-kb", "members-kb"},
		},
		{
			name:   "creator keeps its members KB",
			caller: types.Caller{TenantID: tenant, UserID: "creator", Role: types.TenantRoleContributor},
			member: &listFilterMembers{},
			want:   []string{"tenant-kb", "members-kb"},
		},
		{
			name:   "explicit member keeps members KB",
			caller: types.Caller{TenantID: tenant, UserID: "member", Role: types.TenantRoleContributor},
			member: &listFilterMembers{
				roles:       map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer},
				memberKBIDs: map[string][]string{"members-kb": {"members-kb"}},
			},
			want: []string{"tenant-kb", "members-kb"},
		},
		{
			name:   "non-member contributor loses only the members KB",
			caller: types.Caller{TenantID: tenant, UserID: "stranger", Role: types.TenantRoleContributor},
			member: &listFilterMembers{},
			want:   []string{"tenant-kb"},
		},
		{
			name:   "workspace viewer member keeps viewer access",
			caller: types.Caller{TenantID: tenant, UserID: "viewer", Role: types.TenantRoleViewer},
			member: &listFilterMembers{
				roles:       map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer},
				memberKBIDs: map[string][]string{"members-kb": {"members-kb"}},
			},
			want: []string{"tenant-kb", "members-kb"},
		},
		{
			name:   "synthetic principal never sees members KBs",
			caller: types.Caller{TenantID: tenant, UserID: "system-7", Role: types.TenantRoleViewer},
			member: &listFilterMembers{},
			want:   []string{"tenant-kb"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.member.acls == nil {
				tt.member.acls = map[string]*types.KBAccessRecord{}
			}
			tt.member.acls["members-kb"] = &types.KBAccessRecord{
				ID: "members-kb", TenantID: tenant, CreatorID: "creator",
				Visibility: types.KBVisibilityMembers,
			}
			kbs := []*types.KnowledgeBase{
				listFilterKB("tenant-kb", types.KBVisibilityTenant),
				// A members-only row does not have to be ACLLoaded: the filter
				// must consult the lookup instead of trusting a bare row.
				{ID: "members-kb", TenantID: tenant, Visibility: types.KBVisibilityMembers},
			}
			got := FilterReadableKnowledgeBases(listFilterContext(tt.caller, tt.ctx...), tenant, kbs, tt.member)
			require.Equal(t, tt.want, listFilterIDs(got))
			if types.IsSyntheticUserID(tt.caller.UserID) {
				require.Zero(t, tt.member.memberCalls, "synthetic principals never prefetch membership")
			} else {
				require.Equal(t, 1, tt.member.memberCalls, "membership must be prefetched once")
			}
		})
	}
}

func TestFilterReadableKnowledgeBasesWorkerAndCrossTenantPassthrough(t *testing.T) {
	kbs := []*types.KnowledgeBase{
		listFilterKB("tenant-kb", types.KBVisibilityTenant),
		listFilterKB("members-kb", types.KBVisibilityMembers),
	}
	members := &listFilterMembers{}

	t.Run("worker context without a user is not filtered", func(t *testing.T) {
		ctx := types.WithExecutionTenant(
			listFilterContext(types.Caller{TenantID: 7, Role: types.TenantRoleViewer}), 7)
		require.Equal(t, []string{"tenant-kb", "members-kb"},
			listFilterIDs(FilterReadableKnowledgeBases(ctx, 7, kbs, members)))
		require.Zero(t, members.memberCalls)
	})

	t.Run("caller without a tenant context is not filtered", func(t *testing.T) {
		ctx := listFilterContext(types.Caller{UserID: "user", Role: types.TenantRoleContributor})
		require.Equal(t, []string{"tenant-kb", "members-kb"},
			listFilterIDs(FilterReadableKnowledgeBases(ctx, 7, kbs, members)))
	})

	t.Run("listing another tenant is not filtered", func(t *testing.T) {
		ctx := listFilterContext(types.Caller{TenantID: 8, UserID: "user", Role: types.TenantRoleContributor})
		require.Equal(t, []string{"tenant-kb", "members-kb"},
			listFilterIDs(FilterReadableKnowledgeBases(ctx, 7, kbs, members)))
	})
}

func TestFilterReadableKnowledgeBasesMachineRules(t *testing.T) {
	const tenant = uint64(7)
	members := &listFilterMembers{acls: map[string]*types.KBAccessRecord{
		"members-kb": {ID: "members-kb", TenantID: tenant, Visibility: types.KBVisibilityMembers},
	}}
	kbs := []*types.KnowledgeBase{
		listFilterKB("tenant-kb", types.KBVisibilityTenant),
		{ID: "members-kb", TenantID: tenant, Visibility: types.KBVisibilityMembers},
		listFilterKB("unlisted-kb", types.KBVisibilityTenant),
	}
	fullAccessCtx := types.WithTenantAPIKeyScope(
		listFilterContext(types.Caller{TenantID: tenant, UserID: "system-7", Role: types.TenantRoleOwner}),
		types.TenantAPIKeyScope{FullAccess: true},
	)
	require.Equal(t, []string{"tenant-kb", "members-kb", "unlisted-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(fullAccessCtx, tenant, kbs, members)))

	restrictedCtx := types.WithTenantAPIKeyScope(
		listFilterContext(types.Caller{TenantID: tenant, UserID: "system-7", Role: types.TenantRoleViewer}),
		types.TenantAPIKeyScope{KnowledgeBaseIDs: types.StringArray{"members-kb"}},
	)
	require.Equal(t, []string{"members-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(restrictedCtx, tenant, kbs, members)),
		"an allow-list is an explicit grant for the named KB only")

	emptyScopeCtx := types.WithTenantAPIKeyScope(
		listFilterContext(types.Caller{TenantID: tenant, UserID: "system-7", Role: types.TenantRoleViewer}),
		types.TenantAPIKeyScope{},
	)
	require.Equal(t, []string{"tenant-kb", "unlisted-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(emptyScopeCtx, tenant, kbs, members)),
		"an empty-allow-list machine principal never sees a members-only KB")
}

func TestFilterReadableKnowledgeBasesFailsClosedOnLookupErrors(t *testing.T) {
	const tenant = uint64(7)
	lookupErr := errors.New("acl store unavailable")
	members := &listFilterMembers{
		acls:    map[string]*types.KBAccessRecord{},
		aclErrs: map[string]error{"members-kb": lookupErr},
	}
	kbs := []*types.KnowledgeBase{
		listFilterKB("tenant-kb", types.KBVisibilityTenant),
		{ID: "members-kb", TenantID: tenant, Visibility: types.KBVisibilityMembers},
	}
	ctx := listFilterContext(
		types.Caller{TenantID: tenant, UserID: "user", Role: types.TenantRoleContributor})
	require.Equal(t, []string{"tenant-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(ctx, tenant, kbs, members)))

	// A failed membership prefetch must not drop rows: the filter falls back to
	// a per-KB MemberRole lookup and keeps the tenant-visible rows.
	members = &listFilterMembers{
		acls: map[string]*types.KBAccessRecord{
			"members-kb": {ID: "members-kb", TenantID: tenant, Visibility: types.KBVisibilityMembers},
		},
		memberErr: lookupErr,
	}
	require.Equal(t, []string{"tenant-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(ctx, tenant, kbs, members)))
	require.Equal(t, 1, members.roleCalls)
}

func TestFilterReadableKnowledgeBasesNilLookupKeepsLegacyRows(t *testing.T) {
	ctx := listFilterContext(
		types.Caller{TenantID: 7, UserID: "user", Role: types.TenantRoleContributor})
	kbs := []*types.KnowledgeBase{
		listFilterKB("tenant-kb", types.KBVisibilityTenant),
		{ID: "members-kb", TenantID: 7, Visibility: types.KBVisibilityMembers},
	}
	require.Equal(t, []string{"tenant-kb", "members-kb"},
		listFilterIDs(FilterReadableKnowledgeBases(ctx, 7, kbs, nil)),
		"an unwired lookup keeps pre-ACL behaviour for unit-test callers")
}
