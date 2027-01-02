package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGetKnowledgeFileRechecksGrantBeforeOpening(t *testing.T) {
	repo := &replaceFileRepo{
		row: types.Knowledge{
			ID: "doc", Type: types.KnowledgeTypeManual, KnowledgeBaseID: "kb", TenantID: 7,
		},
	}
	s := &knowledgeService{repo: repo}
	caller := types.Caller{TenantID: 1, UserID: "member", Role: types.TenantRoleAdmin}
	ctx := types.WithCaller(context.Background(), caller)
	grant := &access.KBAccess{
		Caller: caller, KnowledgeBase: &types.KnowledgeBase{ID: "kb", TenantID: 7},
		EffectiveTenantID: 7, Permission: types.OrgRoleViewer,
	}
	scoped := grant.Context(ctx)
	r, _, err := s.GetKnowledgeFile(scoped, "doc")
	require.NoError(t, err)
	require.NoError(t, r.Close())
	for _, tc := range []struct {
		name, kb string
		ctx      context.Context
		meta     string
	}{
		{"no grant", "kb", types.WithExecutionTenant(ctx, 7), ""},
		{"changed KB", "other", scoped, ""},
		{
			"in transfer", "kb", scoped,
			fmt.Sprintf(`{"%s":{"operation":"move","phase":"moving"}}`, types.KnowledgeTransferMetadataKey),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo.row.KnowledgeBaseID = tc.kb
			repo.row.Metadata = []byte(tc.meta)
			r, _, err := s.GetKnowledgeFile(tc.ctx, "doc")
			require.Error(t, err)
			require.Nil(t, r)
		})
	}
}
