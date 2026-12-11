package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// copySnapshotCloner records the member snapshots CopyKnowledgeBase requests.
type copySnapshotCloner struct {
	calls       [][2]string
	counts      []int
	count       int
	err         error
	sourceRoles []types.Caller
}

func (c *copySnapshotCloner) CloneMembersCount(
	_ context.Context, sourceKBID, targetKBID string, actor types.Caller,
) (int, error) {
	c.calls = append(c.calls, [2]string{sourceKBID, targetKBID})
	c.counts = append(c.counts, c.count)
	c.sourceRoles = append(c.sourceRoles, actor)
	return c.count, c.err
}

func copyVisibilityService(t *testing.T, cloner *copySnapshotCloner) (*knowledgeBaseService, *fakeKBRepo) {
	t.Helper()
	repo := newFakeKBRepo()
	repo.rows["members-src"] = &types.KnowledgeBase{
		ID: "members-src", TenantID: 7, Name: "restricted",
		Visibility: types.KBVisibilityMembers, CreatorID: "creator",
	}
	repo.rows["tenant-src"] = &types.KnowledgeBase{
		ID: "tenant-src", TenantID: 7, Name: "open",
		Visibility: types.KBVisibilityTenant, CreatorID: "creator",
	}
	svc := newPR3KBService(repo, &fakeRegistry{}, &fakeOwnership{})
	if cloner != nil {
		svc.kbMemberCloner = cloner
	}
	return svc, repo
}

func copyTaskContext(t *testing.T, source, target *types.KnowledgeBase, create bool) context.Context {
	t.Helper()
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "member", Role: types.TenantRoleContributor,
	})
	ctx, err := access.WithKBTransferTask(
		ctx, source, target, 7, access.KBTransferClone, "copy-task", create)
	require.NoError(t, err)
	return ctx
}

func TestCopyKnowledgeBaseStampsMembersVisibilityAndSnapshotsMembers(t *testing.T) {
	cloner := &copySnapshotCloner{count: 2}
	svc, repo := copyVisibilityService(t, cloner)
	source := repo.rows["members-src"]
	destination := &types.KnowledgeBase{ID: "reserved", TenantID: 7, CreatorID: "member"}
	ctx := copyTaskContext(t, source, destination, true)

	_, target, err := svc.CopyKnowledgeBase(ctx, "members-src", "reserved")
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityMembers, target.Visibility.Normalize())
	require.Equal(t, [][2]string{{"members-src", "reserved"}}, cloner.calls)
	require.Equal(t, "member", cloner.sourceRoles[0].UserID)
	require.Contains(t, repo.rows, "reserved")

	// A retried task reloads the reserved destination and repeats the
	// idempotent snapshot; the repository skips rows it already wrote.
	_, target, err = svc.CopyKnowledgeBase(ctx, "members-src", "reserved")
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityMembers, target.Visibility.Normalize())
	require.Len(t, cloner.calls, 2)
	require.Len(t, repo.rows, 3, "the retry must not create a second KB")
}

func TestCopyKnowledgeBaseTenantSourceKeepsTenantVisibilityAndSkipsSnapshot(t *testing.T) {
	cloner := &copySnapshotCloner{}
	svc, repo := copyVisibilityService(t, cloner)
	source := repo.rows["tenant-src"]
	destination := &types.KnowledgeBase{ID: "reserved", TenantID: 7, CreatorID: "member"}
	ctx := copyTaskContext(t, source, destination, true)

	_, target, err := svc.CopyKnowledgeBase(ctx, "tenant-src", "reserved")
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityTenant, target.Visibility.Normalize())
	require.Empty(t, cloner.calls, "a workspace-visible copy has no member snapshot")
}

func TestCopyKnowledgeBaseMembersSnapshotFailsClosedWhenUnwired(t *testing.T) {
	svc, repo := copyVisibilityService(t, nil)
	source := repo.rows["members-src"]
	destination := &types.KnowledgeBase{ID: "reserved", TenantID: 7, CreatorID: "member"}
	ctx := copyTaskContext(t, source, destination, true)

	_, _, err := svc.CopyKnowledgeBase(ctx, "members-src", "reserved")
	require.ErrorContains(t, err, "member snapshot is not wired")
}

func TestCopyKnowledgeBaseWorkerRejectsStaleVisibilityPair(t *testing.T) {
	cloner := &copySnapshotCloner{}
	svc, repo := copyVisibilityService(t, cloner)
	source := repo.rows["members-src"]
	// Admitted as a create, but a previous attempt already persisted the
	// destination as workspace-visible. The worker must refuse to widen it.
	repo.rows["reserved"] = &types.KnowledgeBase{
		ID: "reserved", TenantID: 7, Visibility: types.KBVisibilityTenant,
	}
	ctx := copyTaskContext(t, source, &types.KnowledgeBase{ID: "reserved", TenantID: 7}, true)

	_, _, err := svc.CopyKnowledgeBase(ctx, "members-src", "reserved")
	require.ErrorIs(t, err, access.ErrKBTransferVisibilityMismatch)
	require.Empty(t, cloner.calls)
}

func TestCopyKnowledgeBaseOntoExistingMembersKBByCreatorDoesNotResnapshot(t *testing.T) {
	cloner := &copySnapshotCloner{}
	svc, repo := copyVisibilityService(t, cloner)
	repo.rows["target"] = &types.KnowledgeBase{
		ID: "target", TenantID: 7, Visibility: types.KBVisibilityMembers, CreatorID: "member",
	}
	source := repo.rows["members-src"]
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "creator", Role: types.TenantRoleContributor,
	})
	ctx, err := access.WithKBTransferTask(
		ctx, source, repo.rows["target"], 7, access.KBTransferClone, "copy-task", false)
	require.NoError(t, err)

	_, target, err := svc.CopyKnowledgeBase(ctx, "members-src", "target")
	require.NoError(t, err)
	require.Equal(t, "target", target.ID)
	require.Empty(t, cloner.calls, "an existing destination keeps its own member set")
}

func TestDuplicateKnowledgeBaseForcesTenantVisibility(t *testing.T) {
	repo := newFakeKBRepo()
	repo.rows["members-src"] = &types.KnowledgeBase{
		ID: "members-src", TenantID: 7, Name: "restricted",
		Visibility: types.KBVisibilityMembers, CreatorID: "creator",
	}
	svc := newPR3KBService(repo, &fakeRegistry{}, &fakeOwnership{})
	ctx := types.WithCaller(context.Background(), types.Caller{
		TenantID: 7, UserID: "user", Role: types.TenantRoleContributor,
	})
	ctx = types.WithExecutionTenant(ctx, 7)
	target, err := svc.DuplicateKnowledgeBase(ctx, "members-src")
	require.NoError(t, err)
	require.Equal(t, types.KBVisibilityTenant, target.Visibility.Normalize())
	require.NotEqual(t, "members-src", target.ID)
}
