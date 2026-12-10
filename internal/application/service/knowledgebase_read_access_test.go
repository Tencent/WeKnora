package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type readAccessRepo struct {
	interfaces.KnowledgeBaseRepository
	tenantID uint64
	policy   *types.KBReadAccess
	calls    int
}

type policyFileBindings struct {
	ids []string
}

func (b policyFileBindings) GetMessageFileBindings(
	context.Context, uint64, string, string,
) (*types.MessageFileBindings, error) {
	return &types.MessageFileBindings{KnowledgeBaseIDs: b.ids}, nil
}

func TestKBReadAccessProtectsLegacyWorkspaceFileProxy(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "11111111-1111-4111-8111-111111111111", Role: types.TenantRoleViewer,
	})
	repo := newFakeKBRepo()
	repo.rows["public"] = &types.KnowledgeBase{ID: "public", TenantID: 7}
	repo.rows["private"] = &types.KnowledgeBase{
		ID: "private", TenantID: 7,
		ReadAccess: &types.KBReadAccess{Mode: "restricted"},
	}
	svc := &knowledgeBaseService{repo: repo}
	require.ErrorIs(t,
		svc.AuthorizeWorkspaceFileRead(ctx, "resource://secret", policyFileBindings{[]string{"private"}}),
		access.ErrNotFound)
	require.NoError(t, svc.AuthorizeWorkspaceFileRead(ctx, "resource://shared",
		policyFileBindings{[]string{"private", "public"}}))
	require.ErrorIs(t, svc.AuthorizeWorkspaceFileRead(ctx, "local://unregistered", policyFileBindings{}),
		access.ErrNotFound)
	require.ErrorIs(t, svc.AuthorizeWorkspaceFileRead(ctx, "resource://secret", nil), access.ErrNotFound)
	delete(repo.rows, "private")
	require.NoError(t, svc.AuthorizeWorkspaceFileRead(ctx, "local://legacy", nil), "unchanged until policy opt-in")
}

func (r *readAccessRepo) SetKnowledgeBaseReadAccess(
	_ context.Context, tenantID uint64, _ string, policy *types.KBReadAccess,
) error {
	r.tenantID, r.policy = tenantID, policy
	r.calls++
	return nil
}

func TestKBReadAccessChangesRequireWorkspaceAdmin(t *testing.T) {
	for _, role := range []types.TenantRole{
		types.TenantRoleViewer, types.TenantRoleContributor, types.TenantRoleAdmin, types.TenantRoleOwner,
	} {
		t.Run(string(role), func(t *testing.T) {
			r := &readAccessRepo{}
			ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: role})
			err := (&knowledgeBaseService{repo: r}).SetKnowledgeBaseReadAccess(
				ctx, "kb", &types.KBReadAccess{Mode: "restricted"},
			)
			if role.HasPermission(types.TenantRoleAdmin) {
				require.NoError(t, err)
				require.Equal(t, 1, r.calls)
				require.EqualValues(t, 7, r.tenantID)
			} else {
				require.Error(t, err)
				require.Zero(t, r.calls)
			}
		})
	}
}

func TestKBReadAccessListingObservesRevocation(t *testing.T) {
	const userID = "11111111-1111-4111-8111-111111111111"
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: userID, Role: types.TenantRoleViewer,
	})
	restricted := &types.KnowledgeBase{
		ID: "private", TenantID: 7,
		ReadAccess: &types.KBReadAccess{Mode: "restricted", UserIDs: []string{userID}},
	}
	all := []*types.KnowledgeBase{{ID: "public", TenantID: 7}, restricted}
	require.Len(t, filterReadableOwnedKBs(ctx, all), 2)
	restricted.ReadAccess.UserIDs = nil
	visible := filterReadableOwnedKBs(ctx, all)
	require.Len(t, visible, 1)
	require.Equal(t, "public", visible[0].ID)
}

func TestKBReadAccessRejectsCompatibilityAdmin(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleAdmin})
	ctx = context.WithValue(ctx, types.TenantRoleTrustedContextKey, false)
	r := &readAccessRepo{}
	require.Error(t, (&knowledgeBaseService{repo: r}).SetKnowledgeBaseReadAccess(
		ctx, "kb", &types.KBReadAccess{Mode: "restricted"}))
	require.Zero(t, r.calls)
	repo := newFakeKBRepo()
	repo.rows["private"] = &types.KnowledgeBase{
		ID: "private", TenantID: 7,
		ReadAccess: &types.KBReadAccess{Mode: "restricted"},
	}
	require.ErrorIs(t, (&knowledgeBaseService{repo: repo}).AuthorizeWorkspaceFileRead(
		ctx, "resource://secret", policyFileBindings{[]string{"private"}}), access.ErrNotFound)
}
