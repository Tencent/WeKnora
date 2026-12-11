package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// listFilterLookup is the KBMemberLookup stub used by the list-filter tests.
type listFilterLookup struct {
	acls      map[string]*types.KBAccessRecord
	roles     map[string]types.OrgMemberRole
	memberIDs []string
}

func (l *listFilterLookup) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	return l.acls[kbID], nil
}

func (l *listFilterLookup) MemberRole(_ context.Context, kbID, _ string) (types.OrgMemberRole, error) {
	return l.roles[kbID], nil
}

func (l *listFilterLookup) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return append([]string(nil), l.memberIDs...), nil
}

type listFilterKnowledgeRepo struct {
	interfaces.KnowledgeRepository
}

func (r *listFilterKnowledgeRepo) CountKnowledgeByKnowledgeBaseID(
	context.Context, uint64, string,
) (int64, error) {
	return 0, nil
}

func (r *listFilterKnowledgeRepo) CountKnowledgeByStatus(
	context.Context, uint64, string, []string,
) (int64, error) {
	return 0, nil
}

type listFilterChunkRepo struct {
	interfaces.ChunkRepository
}

func (r *listFilterChunkRepo) CountChunksByKnowledgeBaseID(context.Context, uint64, string) (int64, error) {
	return 0, nil
}

func newListFilterKBService(t *testing.T) *knowledgeBaseService {
	t.Helper()
	repo := newFakeKBRepo()
	repo.rows["tenant-kb"] = &types.KnowledgeBase{
		ID: "tenant-kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
	}
	repo.rows["members-kb"] = &types.KnowledgeBase{
		ID: "members-kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		Visibility: types.KBVisibilityMembers, CreatorID: "creator",
	}
	return &knowledgeBaseService{
		repo:      repo,
		kgRepo:    &listFilterKnowledgeRepo{},
		chunkRepo: &listFilterChunkRepo{},
		kbMemberService: &listFilterLookup{
			acls: map[string]*types.KBAccessRecord{
				"tenant-kb":  {ID: "tenant-kb", TenantID: 1, Visibility: types.KBVisibilityTenant},
				"members-kb": {ID: "members-kb", TenantID: 1, CreatorID: "creator", Visibility: types.KBVisibilityMembers}, //nolint:lll
			},
			memberIDs: []string{"members-kb"},
		},
	}
}

func listFilterCaller(userID string, role types.TenantRole) context.Context {
	return types.WithExecutionTenant(
		types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: userID, Role: role}),
		1,
	)
}

func TestListKnowledgeBasesAppliesMemberFilter(t *testing.T) {
	svc := newListFilterKBService(t)

	t.Run("non-member sees only tenant KBs", func(t *testing.T) {
		kbs, err := svc.ListKnowledgeBases(
			listFilterCaller("stranger", types.TenantRoleContributor))
		require.NoError(t, err)
		ids := make([]string, 0, len(kbs))
		for _, kb := range kbs {
			ids = append(ids, kb.ID)
		}
		require.ElementsMatch(t, []string{"tenant-kb"}, ids)
	})

	t.Run("member sees the members KB", func(t *testing.T) {
		lookup := svc.kbMemberService.(*listFilterLookup)
		lookup.roles = map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer}
		t.Cleanup(func() { lookup.roles = nil })
		kbs, err := svc.ListKnowledgeBases(
			listFilterCaller("member", types.TenantRoleContributor))
		require.NoError(t, err)
		require.Len(t, kbs, 2)
	})

	t.Run("tenant admin sees every KB", func(t *testing.T) {
		kbs, err := svc.ListKnowledgeBases(listFilterCaller("admin", types.TenantRoleAdmin))
		require.NoError(t, err)
		require.Len(t, kbs, 2)
	})

	t.Run("worker context without a user keeps every row", func(t *testing.T) {
		ctx := types.WithExecutionTenant(context.Background(), 1)
		kbs, err := svc.ListKnowledgeBases(ctx)
		require.NoError(t, err)
		require.Len(t, kbs, 2)
	})
}

func TestListKnowledgeBasesByTenantIDPassesThroughCrossTenant(t *testing.T) {
	svc := newListFilterKBService(t)
	// A shared agent lists its source workspace with the caller's own tenant in
	// context; the §5.6 filter must not misread that as a same-tenant list.
	ctx := types.WithExecutionTenant(
		types.WithCaller(context.Background(), types.Caller{
			TenantID: 2, UserID: "visitor", Role: types.TenantRoleContributor,
		}),
		2,
	)
	kbs, err := svc.ListKnowledgeBasesByTenantID(ctx, 1)
	require.NoError(t, err)
	require.Len(t, kbs, 2)
}

// searchTargetKBService is the KnowledgeBaseService surface buildSearchTargets
// needs: the KB lookup without a tenant filter.
type searchTargetKBService struct {
	interfaces.KnowledgeBaseService
	kbs []*types.KnowledgeBase
}

func (s *searchTargetKBService) GetKnowledgeBasesByIDsOnly(
	_ context.Context, ids []string,
) ([]*types.KnowledgeBase, error) {
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	var out []*types.KnowledgeBase
	for _, kb := range s.kbs {
		if wanted[kb.ID] {
			out = append(out, kb)
		}
	}
	return out, nil
}

func TestBuildSearchTargetsExcludesMembersOnlyKBForNonMember(t *testing.T) {
	kbs := []*types.KnowledgeBase{
		{ID: "tenant-kb", TenantID: 1},
		{ID: "members-kb", TenantID: 1, Visibility: types.KBVisibilityMembers, CreatorID: "creator"},
	}
	members := &listFilterLookup{
		acls: map[string]*types.KBAccessRecord{
			"tenant-kb":  {ID: "tenant-kb", TenantID: 1, Visibility: types.KBVisibilityTenant},
			"members-kb": {ID: "members-kb", TenantID: 1, CreatorID: "creator", Visibility: types.KBVisibilityMembers},
		},
	}
	session := &sessionService{
		knowledgeBaseService: &searchTargetKBService{kbs: kbs},
		kbMemberService:      members,
	}
	ctx := types.WithExecutionTenant(
		types.WithCaller(context.Background(), types.Caller{
			TenantID: 1, UserID: "stranger", Role: types.TenantRoleContributor,
		}),
		1,
	)
	targets, err := session.buildSearchTargets(ctx, 1, []string{"tenant-kb", "members-kb"}, nil, nil)
	require.NoError(t, err)
	require.Len(t, targets, 1)
	require.Equal(t, "tenant-kb", targets[0].KnowledgeBaseID)

	// The same request from a member resolves both KBs.
	members.roles = map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer}
	targets, err = session.buildSearchTargets(ctx, 1, []string{"tenant-kb", "members-kb"}, nil, nil)
	require.NoError(t, err)
	require.Len(t, targets, 2)
}

// TestGetKnowledgeBatchWithSharedAccessDropsMembersOnlyKB is the default
// (non-agent) batch regression for the read path: a same-tenant caller who is
// not a member of a members-only KB must not receive its documents even when
// they pass known knowledge ids.
func TestGetKnowledgeBatchWithSharedAccessDropsMembersOnlyKB(t *testing.T) {
	svc, db := newKnowledgeSharedAccessService(t, nil)
	seedKnowledge(t, db, &types.Knowledge{ID: "open-doc", TenantID: 1, KnowledgeBaseID: "open-kb"})
	seedKnowledge(t, db, &types.Knowledge{ID: "secret-doc", TenantID: 1, KnowledgeBaseID: "members-kb"})
	svc.kbMemberService = &listFilterLookup{
		acls: map[string]*types.KBAccessRecord{
			"open-kb":    {ID: "open-kb", TenantID: 1, Visibility: types.KBVisibilityTenant},
			"members-kb": {ID: "members-kb", TenantID: 1, CreatorID: "creator", Visibility: types.KBVisibilityMembers},
		},
	}
	rows, err := svc.GetKnowledgeBatchWithSharedAccess(
		newSharedAccessContext(), 1, []string{"open-doc", "secret-doc"})
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "open-doc", rows[0].ID)

	member := &listFilterLookup{
		acls:  svc.kbMemberService.(*listFilterLookup).acls,
		roles: map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer},
	}
	svc.kbMemberService = member
	rows, err = svc.GetKnowledgeBatchWithSharedAccess(
		newSharedAccessContext(), 1, []string{"open-doc", "secret-doc"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
}

// searchScopeRepo records the scopes the default document search resolves.
type searchScopeRepo struct {
	interfaces.KnowledgeRepository
	scopes []types.KnowledgeSearchScope
}

func (r *searchScopeRepo) SearchKnowledgeInScopes(
	_ context.Context,
	scopes []types.KnowledgeSearchScope,
	_ string,
	_, _ int,
	_ []string,
) ([]*types.Knowledge, bool, int64, error) {
	r.scopes = scopes
	return nil, false, 0, nil
}

// TestDefaultDocumentSearchExcludesMembersOnlyKB pins the default
// /knowledge/search branch: it inherits the §5.6 list filter through
// ListKnowledgeBases, so a members-only KB never becomes a search scope.
func TestDefaultDocumentSearchExcludesMembersOnlyKB(t *testing.T) {
	repo := newFakeKBRepo()
	repo.rows["tenant-kb"] = &types.KnowledgeBase{
		ID: "tenant-kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
	}
	repo.rows["members-kb"] = &types.KnowledgeBase{
		ID: "members-kb", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		Visibility: types.KBVisibilityMembers, CreatorID: "creator",
	}
	members := &listFilterLookup{
		acls: map[string]*types.KBAccessRecord{
			"tenant-kb":  {ID: "tenant-kb", TenantID: 1, Visibility: types.KBVisibilityTenant},
			"members-kb": {ID: "members-kb", TenantID: 1, CreatorID: "creator", Visibility: types.KBVisibilityMembers},
		},
	}
	kbService := &knowledgeBaseService{
		repo:            repo,
		kgRepo:          &listFilterKnowledgeRepo{},
		chunkRepo:       &listFilterChunkRepo{},
		kbMemberService: members,
	}
	searchRepo := &searchScopeRepo{}
	svc := &knowledgeService{kbService: kbService, repo: searchRepo}
	ctx := listFilterCaller("stranger", types.TenantRoleContributor)
	_, _, _, err := svc.SearchKnowledge(ctx, "report", 0, 10, nil)
	require.NoError(t, err)
	require.Equal(t, []types.KnowledgeSearchScope{{TenantID: 1, KBID: "tenant-kb"}}, searchRepo.scopes)

	members.roles = map[string]types.OrgMemberRole{"members-kb": types.OrgRoleViewer}
	members.memberIDs = []string{"members-kb"}
	ctx = listFilterCaller("member", types.TenantRoleContributor)
	_, _, _, err = svc.SearchKnowledge(ctx, "report", 0, 10, nil)
	require.NoError(t, err)
	require.Len(t, searchRepo.scopes, 2)
}
