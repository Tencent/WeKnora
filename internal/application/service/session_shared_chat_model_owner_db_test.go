package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSharedChatModelOwnerUsesActualScopedRepository(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			db := syncdb.Open(t, dialect)
			require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Model{}))
			models := []types.Model{
				{
					ID: "local-model", TenantID: 2, Name: "local", Type: types.ModelTypeKnowledgeQA,
					Source: types.ModelSourceLocal, Status: types.ModelStatusActive,
				},
				{
					ID: "owner-model", TenantID: 1, Name: "remote", Type: types.ModelTypeKnowledgeQA,
					Source: types.ModelSourceRemote, Status: types.ModelStatusActive,
				},
			}
			require.NoError(t, db.Create(&models).Error)
			kbs := []types.KnowledgeBase{
				{ID: "local", TenantID: 2, Name: "local", SummaryModelID: "local-model"},
				{ID: "shared", TenantID: 1, Name: "shared", SummaryModelID: "owner-model"},
			}
			require.NoError(t, db.Create(&kbs).Error)
			modelSvc := &modelService{repo: repository.NewModelRepository(db)}
			svc := &sessionService{
				modelService:         modelSvc,
				knowledgeBaseService: &knowledgeBaseService{repo: repository.NewKnowledgeBaseRepository(db)},
			}
			ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(2))
			_, err := modelSvc.GetModelByID(ctx, "owner-model")
			require.ErrorIs(t, err, ErrModelNotFound, "the actual repository must keep the private model tenant-scoped")
			shared := (&access.KBAccess{
				KnowledgeBase: &kbs[1], Caller: types.CallerFromContext(ctx),
				EffectiveTenantID: 1, Permission: types.OrgRoleViewer,
			}).WithGrant(ctx)
			id, owner, err := svc.resolveChatModelForOwner(shared, &types.QARequest{}, []string{"local", "shared"}, nil)
			require.NoError(t, err)
			require.Equal(t, "owner-model", id, "remote-model preference requires an actual owner-scoped metadata read")
			require.Equal(t, uint64(1), owner)
			require.Equal(t, uint64(2), types.MustTenantIDFromContext(shared))
			require.Equal(t, uint64(2), types.CallerFromContext(shared).TenantID)
			restricted := types.WithTenantAPIKeyScope(shared, types.TenantAPIKeyScope{
				KeyID: 1, KnowledgeBaseRestricted: true, KnowledgeBaseIDs: types.StringArray{"local"},
			})
			id, owner, err = svc.resolveChatModelForOwner(
				restricted,
				&types.QARequest{},
				[]string{"local", "shared"},
				nil,
			)
			require.NoError(t, err)
			require.Equal(t, "local-model", id, "a trusted source grant cannot defeat the API key scope")
			require.Equal(t, uint64(2), owner)
		})
	}
}
