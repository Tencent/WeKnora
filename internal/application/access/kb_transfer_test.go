package access

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestTransferAdmissionRequiresIndependentGrants(t *testing.T) {
	source, target := &types.KnowledgeBase{ID: "source", TenantID: 1}, &types.KnowledgeBase{ID: "target", TenantID: 1}
	ctx := types.WithCaller(
		context.Background(),
		types.Caller{TenantID: 1, UserID: "user", Role: types.TenantRoleAdmin},
	)
	_, err := WithKBTransfer(ctx, source, target, KBTransferMove, "task", false)
	require.ErrorIs(t, err, ErrForbidden)
	request := KBRequest{Caller: types.CallerFromContext(ctx)}
	sourceRead, err := ResolveKB(ctx, request, source, types.OrgRoleViewer, nil, nil, nil)
	require.NoError(t, err)
	targetRead, err := ResolveKB(ctx, request, target, types.OrgRoleViewer, nil, nil, nil)
	require.NoError(t, err)
	reads := targetRead.WithGrant(sourceRead.WithGrant(ctx))
	_, err = WithKBTransfer(reads, source, target, KBTransferClone, "task", false)
	require.ErrorIs(t, err, ErrForbidden, "owner read projection must not authorize target replacement")
	targetWrite, err := ResolveKB(ctx, request, target, types.OrgRoleEditor, nil, nil, nil)
	require.NoError(t, err)
	cloneCtx, err := WithKBTransfer(targetWrite.WithGrant(reads), source, target, KBTransferClone, "task", false)
	require.NoError(t, err)
	require.NoError(t, RequireKBTransfer(logger.CloneContext(cloneCtx), source, target, KBTransferClone))
	require.False(t, HasKBGrant(cloneCtx, source.ID, 1, types.OrgRoleEditor))
	_, err = WithKBTransfer(targetWrite.WithGrant(reads), source, target, KBTransferMove, "task", false)
	require.ErrorIs(t, err, ErrForbidden)
}

func TestTransferTaskScopeIsExactAndDoesNotCreateCaller(t *testing.T) {
	source, target := &types.KnowledgeBase{ID: "source", TenantID: 7}, &types.KnowledgeBase{ID: "target", TenantID: 7}
	ctx, err := WithKBTransferTask(context.Background(), source, target, 7, KBTransferMove, "task", false)
	require.NoError(t, err)
	ctx = logger.CloneContext(ctx)
	require.Zero(t, types.CallerFromContext(ctx).TenantID)
	require.NoError(t, RequireKBTransfer(ctx, source, target, KBTransferMove))
	require.ErrorIs(t, RequireKBTransfer(ctx, source, target, KBTransferClone), ErrForbidden)
	require.ErrorIs(
		t,
		RequireKBTransfer(ctx, source, &types.KnowledgeBase{ID: "third", TenantID: 7}, KBTransferMove),
		ErrForbidden,
	)
	require.False(t, HasKBGrant(ctx, "third", 7, types.OrgRoleViewer))
	_, err = WithKBTransferTask(
		ctx,
		source,
		&types.KnowledgeBase{ID: "target", TenantID: 8},
		7,
		KBTransferMove,
		"task",
		false,
	)
	require.ErrorIs(t, err, ErrForbidden)
	changed := types.WithCaller(ctx, types.Caller{TenantID: 7, UserID: "different"})
	require.ErrorIs(t, RequireKBTransfer(changed, source, target, KBTransferMove), ErrForbidden)
}

func TestTransferAPICapabilitiesRemainSeparate(t *testing.T) {
	source, target := &types.KnowledgeBase{ID: "source", TenantID: 1}, &types.KnowledgeBase{ID: "target", TenantID: 1}
	for _, tc := range []struct {
		operation  KBTransferOperation
		capability string
		create     bool
		ids        []string
		allowed    bool
	}{
		{KBTransferClone, "manage_kbs", false, []string{"source", "target"}, true},
		{KBTransferClone, "ingest", false, []string{"source", "target"}, false},
		{KBTransferMove, "ingest", false, []string{"source", "target"}, true},
		{KBTransferMove, "manage_kbs", false, []string{"source", "target"}, false},
		{KBTransferMove, "ingest", false, []string{"source"}, false},
		{KBTransferClone, "manage_kbs", true, []string{"source"}, true},
	} {
		t.Run(
			fmt.Sprintf("%s/%s/create=%v/ids=%d", tc.operation, tc.capability, tc.create, len(tc.ids)),
			func(t *testing.T) {
				ctx, err := WithKBTransferTask(context.Background(), source, target, 1, tc.operation, "task", tc.create)
				require.NoError(t, err)
				ctx = types.WithTenantAPIKeyScope(
					ctx,
					types.TenantAPIKeyScope{Capabilities: types.StringArray{tc.capability}, KnowledgeBaseIDs: tc.ids},
				)
				require.Equal(t, tc.allowed, RequireKBTransfer(ctx, source, target, tc.operation) == nil)
			},
		)
	}
}

func TestValidateKBTransferCompatibilityAllowsCrossStorageCloneButBlocksMove(t *testing.T) {
	backendA := "backend-a"
	backendB := "backend-b"
	source := &types.KnowledgeBase{
		ID:                    "kb-src",
		TenantID:              1,
		Type:                  types.KnowledgeBaseTypeDocument,
		EmbeddingModelID:      "emb-1",
		StorageBackendID:      &backendA,
		StorageProviderConfig: &types.StorageProviderConfig{Provider: "s3"},
	}
	target := &types.KnowledgeBase{
		ID:                    "kb-dst",
		TenantID:              1,
		Type:                  types.KnowledgeBaseTypeDocument,
		EmbeddingModelID:      "emb-1",
		StorageBackendID:      &backendB,
		StorageProviderConfig: &types.StorageProviderConfig{Provider: "cos"},
	}

	require.NoError(t, ValidateKBTransferCompatibility(source, target, KBTransferClone, "", nil))
	require.ErrorContains(t,
		ValidateKBTransferCompatibility(source, target, KBTransferMove, "reuse_vectors", nil),
		"different storage instances",
	)
	require.ErrorContains(t,
		ValidateKBTransferCompatibility(source, target, KBTransferMove, "reparse", nil),
		"different storage instances",
	)
}

func TestValidateTransferVisibilityMatrix(t *testing.T) {
	members := func(id, creator string) *types.KnowledgeBase {
		return &types.KnowledgeBase{ID: id, TenantID: 1, CreatorID: creator, Visibility: types.KBVisibilityMembers}
	}
	tenant := func(id, creator string) *types.KnowledgeBase {
		return &types.KnowledgeBase{ID: id, TenantID: 1, CreatorID: creator, Visibility: types.KBVisibilityTenant}
	}
	caller := func(userID string, role types.TenantRole) context.Context {
		return types.WithCaller(context.Background(), types.Caller{TenantID: 1, UserID: userID, Role: role})
	}

	t.Run("tenant source is unchanged", func(t *testing.T) {
		require.NoError(t, ValidateTransferVisibility(
			caller("stranger", types.TenantRoleContributor),
			tenant("src", "creator"), tenant("dst", "creator"), KBTransferClone, false))
		require.NoError(t, ValidateTransferVisibility(
			caller("stranger", types.TenantRoleContributor),
			tenant("src", "creator"), tenant("dst", "creator"), KBTransferMove, false))
	})

	t.Run("copy to a new destination inherits and does not need source ownership", func(t *testing.T) {
		reserved := &types.KnowledgeBase{ID: "reserved", TenantID: 1}
		require.NoError(t, ValidateTransferVisibility(
			caller("member", types.TenantRoleContributor),
			members("src", "creator"), reserved, KBTransferClone, true))
	})

	t.Run("copy onto an existing destination needs members target and source ownership", func(t *testing.T) {
		ctx := caller("member", types.TenantRoleContributor)
		require.ErrorIs(t, ValidateTransferVisibility(
			ctx, members("src", "creator"), tenant("dst", "member"), KBTransferClone, false),
			ErrKBTransferVisibilityMismatch)
		require.ErrorIs(t, ValidateTransferVisibility(
			ctx, members("src", "creator"), members("dst", "member"), KBTransferClone, false),
			ErrKBCopyRequiresOwner)

		require.NoError(t, ValidateTransferVisibility(
			caller("creator", types.TenantRoleContributor),
			members("src", "creator"), members("dst", "other"), KBTransferClone, false))
		require.NoError(t, ValidateTransferVisibility(
			caller("admin", types.TenantRoleAdmin),
			members("src", "creator"), members("dst", "other"), KBTransferClone, false))
	})

	t.Run("move from members needs a members destination and source ownership", func(t *testing.T) {
		require.ErrorIs(t, ValidateTransferVisibility(
			caller("creator", types.TenantRoleContributor),
			members("src", "creator"), tenant("dst", "creator"), KBTransferMove, false),
			ErrKBTransferVisibilityMismatch)
		require.ErrorIs(t, ValidateTransferVisibility(
			caller("member", types.TenantRoleContributor),
			members("src", "creator"), members("dst", "member"), KBTransferMove, false),
			ErrKBTransferRequiresOwner)
		require.NoError(t, ValidateTransferVisibility(
			caller("creator", types.TenantRoleContributor),
			members("src", "creator"), members("dst", "other"), KBTransferMove, false))
	})

	t.Run("worker checkpoint keeps the pair rule without a caller identity", func(t *testing.T) {
		require.ErrorIs(t, ValidateTransferVisibility(
			context.Background(), members("src", "creator"), tenant("dst", "creator"), KBTransferMove, false),
			ErrKBTransferVisibilityMismatch)
		require.NoError(t, ValidateTransferVisibility(
			context.Background(), members("src", "creator"), members("dst", "creator"), KBTransferMove, false))
	})

	t.Run("machine allow-list is an explicit grant", func(t *testing.T) {
		ctx := types.WithTenantAPIKeyScope(
			caller("system-1", types.TenantRoleViewer),
			types.TenantAPIKeyScope{KnowledgeBaseIDs: types.StringArray{"src"}})
		require.NoError(t, ValidateTransferVisibility(
			ctx, members("src", "creator"), members("dst", "other"), KBTransferClone, false))
		scopedEmpty := types.WithTenantAPIKeyScope(
			caller("system-1", types.TenantRoleViewer), types.TenantAPIKeyScope{})
		require.ErrorIs(t, ValidateTransferVisibility(
			scopedEmpty, members("src", "creator"), members("dst", "other"), KBTransferClone, false),
			ErrKBCopyRequiresOwner)
	})
}
