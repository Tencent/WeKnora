package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type scopedSearchKBs struct {
	interfaces.KnowledgeBaseService
	rows []*types.KnowledgeBase
}

func (s scopedSearchKBs) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return s.rows, nil
}

type scopedSearchMembers struct {
	interfaces.KBShareService
	err error
}

func (s scopedSearchMembers) CheckMemberKB(ctx context.Context, kbID string, _ types.Caller) (types.OrgMemberRole, bool, error) {
	switch kbID {
	case "invited":
		_, key := types.TenantAPIKeyScopeFromContext(ctx)
		if !key {
			return types.OrgRoleViewer, true, nil
		}
		return "", true, nil
	case "private":
		return "", true, s.err
	default:
		return "", false, nil
	}
}

func TestScopedFileSearchEnforcesMemberPolicyBeforeQuery(t *testing.T) {
	kbs := scopedSearchKBs{rows: []*types.KnowledgeBase{
		{ID: "legacy", TenantID: 2},
		{ID: "invited", TenantID: 2, MemberSharingEnabled: true},
		{ID: "private", TenantID: 2, MemberSharingEnabled: true},
		{ID: "unresolved", TenantID: 2, MemberSharingEnabled: true},
	}}
	scopes := []types.KnowledgeSearchScope{
		{KBID: "legacy", TenantID: 2},
		{KBID: "invited", TenantID: 2},
		{KBID: "private", TenantID: 2},
		{KBID: "unresolved", TenantID: 2},
		{KBID: "legacy", TenantID: 7},
		{KBID: "missing", TenantID: 2},
	}
	ctx := types.WithExecutionTenant(newSharedAccessContext(), 2)
	t.Run("agent scope preserves legacy and direct member read", func(t *testing.T) {
		repo := &callerScopeSearchRepo{}
		svc := &knowledgeService{kbService: kbs, kbShareService: scopedSearchMembers{}, repo: repo}
		_, _, _, err := svc.SearchKnowledgeForScopes(ctx, scopes, "", 0, 10, nil)
		require.NoError(t, err)
		require.Equal(t, scopes[:2], repo.scopes)
	})
	t.Run("key allow-list preserves legacy only", func(t *testing.T) {
		keyCtx := types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
			KnowledgeBaseIDs: types.StringArray{"legacy", "invited", "private", "unresolved"},
		})
		repo := &callerScopeSearchRepo{}
		svc := &knowledgeService{kbService: kbs, kbShareService: scopedSearchMembers{}, repo: repo}
		_, _, _, err := svc.SearchKnowledgeForScopes(keyCtx, scopes, "", 0, 10, nil)
		require.NoError(t, err)
		require.Equal(t, scopes[:1], repo.scopes)
	})
	t.Run("missing policy can only search legacy data", func(t *testing.T) {
		repo := &callerScopeSearchRepo{}
		svc := &knowledgeService{kbService: kbs, repo: repo}
		_, _, _, err := svc.SearchKnowledgeForScopes(ctx, scopes, "", 0, 10, nil)
		require.NoError(t, err)
		require.Equal(t, scopes[:1], repo.scopes)
	})
	t.Run("lookup failure stops the query", func(t *testing.T) {
		failure := errors.New("member lookup unavailable")
		repo := &callerScopeSearchRepo{}
		svc := &knowledgeService{kbService: kbs, kbShareService: scopedSearchMembers{err: failure}, repo: repo}
		_, _, _, err := svc.SearchKnowledgeForScopes(ctx, scopes, "", 0, 10, nil)
		require.ErrorIs(t, err, failure)
		require.Empty(t, repo.scopes)
	})
}

func TestQueuedCloneRechecksMemberOwners(t *testing.T) {
	for _, tc := range []struct {
		name, sourceOwner, targetOwner, actor string
		allowed                               bool
	}{
		{name: "source became member mode", sourceOwner: "owner", actor: "editor"},
		{name: "target became member mode", targetOwner: "owner", actor: "editor"},
		{name: "old task with no actor", sourceOwner: "owner"},
		{name: "legacy copy with no actor", allowed: true},
		{name: "owner of both libraries", sourceOwner: "owner", targetOwner: "owner", actor: "owner", allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := newFakeKBRepo()
			source := &types.KnowledgeBase{ID: "src", TenantID: 1}
			target := &types.KnowledgeBase{ID: "dst", TenantID: 1}
			repo.rows[source.ID] = source
			repo.rows[target.ID] = target
			svc := newPR3KBService(repo, &fakeRegistry{}, &fakeOwnership{})
			ctx := (types.TaskInitiator{UserID: tc.actor}).Apply(context.Background())
			ctx, err := access.WithKBTransferTask(ctx, source, target, 1, access.KBTransferClone, "queued", false)
			require.NoError(t, err)

			source.CreatorID, source.MemberSharingEnabled = tc.sourceOwner, tc.sourceOwner != ""
			target.CreatorID, target.MemberSharingEnabled = tc.targetOwner, tc.targetOwner != ""
			_, _, err = svc.CopyKnowledgeBase(ctx, source.ID, target.ID)
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, access.ErrForbidden)
			}
		})
	}
}
