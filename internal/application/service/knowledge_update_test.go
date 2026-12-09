package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type knowledgeEditRaceRepo struct {
	interfaces.KnowledgeRepository
	afterRead func()
}

func (r *knowledgeEditRaceRepo) GetKnowledgeByID(ctx context.Context, tenantID uint64, id string) (*types.Knowledge, error) {
	record, err := r.KnowledgeRepository.GetKnowledgeByID(ctx, tenantID, id)
	if err == nil && r.afterRead != nil {
		afterRead := r.afterRead
		r.afterRead = nil
		afterRead()
	}
	return record, err
}

func TestUpdateKnowledgeConcurrentDocumentChanges(t *testing.T) {
	t.Run("keeps concurrent processing state and summary", func(t *testing.T) {
		f := newDocumentWriteFixture(t)
		f.svc.repo = &knowledgeEditRaceRepo{KnowledgeRepository: f.repo, afterRead: func() {
			require.NoError(t, f.repo.UpdateKnowledgeColumns(f.ctx, "doc", map[string]interface{}{
				"parse_status": types.ParseStatusFinalizing, "description": "new summary",
				"summary_status": types.SummaryStatusCompleted,
			}))
		}}
		require.NoError(t, f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: "renamed"}))
		got, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.NoError(t, err)
		require.Equal(t, "renamed", got.Title)
		require.Equal(t, types.ParseStatusFinalizing, got.ParseStatus)
		require.Equal(t, "new summary", got.Description)
		require.Equal(t, types.SummaryStatusCompleted, got.SummaryStatus)
	})

	t.Run("keeps the destination after a move", func(t *testing.T) {
		f := newDocumentWriteFixture(t)
		f.svc.repo = &knowledgeEditRaceRepo{KnowledgeRepository: f.repo, afterRead: func() {
			require.NoError(t, f.repo.UpdateKnowledgeColumns(f.ctx, "doc", map[string]interface{}{"knowledge_base_id": "other"}))
		}}
		err := f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: "renamed"})
		var appErr *apperrors.AppError
		require.ErrorAs(t, err, &appErr)
		require.Equal(t, 409, appErr.HTTPCode)
		got, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.NoError(t, err)
		require.Equal(t, "other", got.KnowledgeBaseID)
		require.Equal(t, "original", got.Title)
	})

	t.Run("keeps a concurrent deletion", func(t *testing.T) {
		f := newDocumentWriteFixture(t)
		f.svc.repo = &knowledgeEditRaceRepo{KnowledgeRepository: f.repo, afterRead: func() {
			require.NoError(t, f.repo.DeleteKnowledge(f.ctx, 7, "doc"))
		}}
		err := f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: "renamed"})
		require.Error(t, err)
		_, err = f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.ErrorIs(t, err, repository.ErrKnowledgeNotFound)
	})

	t.Run("a worker keeps the newer title while completing its parse", func(t *testing.T) {
		f := newDocumentWriteFixture(t)
		worker, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.NoError(t, err)
		require.NoError(t, f.svc.UpdateKnowledge(f.ctx, &types.Knowledge{ID: "doc", Title: "personal title"}))
		applied, err := f.svc.patchKnowledgeProcessing(f.ctx, worker, map[string]interface{}{"title": "parsed page title"})
		require.NoError(t, err)
		require.False(t, applied)
		applied, err = f.svc.patchKnowledgeProcessing(f.ctx, worker, map[string]interface{}{
			"parse_status": types.ParseStatusCompleted, "enable_status": "enabled",
		})
		require.NoError(t, err)
		require.True(t, applied)
		got, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
		require.NoError(t, err)
		require.Equal(t, "personal title", got.Title)
		require.Equal(t, types.ParseStatusCompleted, got.ParseStatus)
	})
}

func TestUpdateKnowledgeExplicitEmptyDescriptionClearsSummary(t *testing.T) {
	t.Parallel()
	repo := &metadataUpdateKnowledgeRepo{knowledge: &types.Knowledge{
		ID:              "knowledge-1",
		TenantID:        7,
		KnowledgeBaseID: "kb-1",
		Description:     "old summary",
		SummaryStatus:   types.SummaryStatusCompleted,
	}}
	service := &knowledgeService{
		repo: repo, kbService: metadataUpdateKBService{},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = (&access.KBAccess{
		KnowledgeBase: &types.KnowledgeBase{
			ID:       "kb-1",
			TenantID: 7,
		},
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleEditor,
	}).Context(
		ctx,
	)

	err := service.UpdateKnowledge(ctx, &types.Knowledge{
		ID:                   "knowledge-1",
		DescriptionSpecified: true,
		Description:          "",
	})
	require.NoError(t, err)
	require.Empty(t, repo.knowledge.Description)
	require.Equal(t, types.SummaryStatusNone, repo.knowledge.SummaryStatus)
}

func TestUpdateKnowledgeOmittedDescriptionPreservesExisting(t *testing.T) {
	t.Parallel()
	repo := &metadataUpdateKnowledgeRepo{knowledge: &types.Knowledge{
		ID:              "knowledge-1",
		TenantID:        7,
		KnowledgeBaseID: "kb-1",
		Description:     "keep me",
		SummaryStatus:   types.SummaryStatusCompleted,
	}}
	service := &knowledgeService{
		repo: repo, kbService: metadataUpdateKBService{},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = (&access.KBAccess{
		KnowledgeBase: &types.KnowledgeBase{
			ID:       "kb-1",
			TenantID: 7,
		},
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleEditor,
	}).Context(
		ctx,
	)

	err := service.UpdateKnowledge(ctx, &types.Knowledge{
		ID:    "knowledge-1",
		Title: "new title",
	})
	require.NoError(t, err)
	require.Equal(t, "new title", repo.knowledge.Title)
	require.Equal(t, "keep me", repo.knowledge.Description)
	require.Equal(t, types.SummaryStatusCompleted, repo.knowledge.SummaryStatus)
}

func TestUpdateKnowledgeManualDescriptionSetsCompletedStatus(t *testing.T) {
	t.Parallel()
	repo := &metadataUpdateKnowledgeRepo{knowledge: &types.Knowledge{
		ID:              "knowledge-1",
		TenantID:        7,
		KnowledgeBaseID: "kb-1",
		SummaryStatus:   types.SummaryStatusFailed,
	}}
	service := &knowledgeService{
		repo: repo, kbService: metadataUpdateKBService{},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = (&access.KBAccess{
		KnowledgeBase: &types.KnowledgeBase{
			ID:       "kb-1",
			TenantID: 7,
		},
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleEditor,
	}).Context(
		ctx,
	)

	err := service.UpdateKnowledge(ctx, &types.Knowledge{
		ID:                   "knowledge-1",
		DescriptionSpecified: true,
		Description:          "manual summary",
	})
	require.NoError(t, err)
	require.Equal(t, "manual summary", repo.knowledge.Description)
	require.Equal(t, types.SummaryStatusCompleted, repo.knowledge.SummaryStatus)
}

func TestUpdateKnowledgeDescriptionOnlyDoesNotTouchMetadata(t *testing.T) {
	t.Parallel()
	repo := &metadataUpdateKnowledgeRepo{knowledge: &types.Knowledge{
		ID:              "knowledge-1",
		TenantID:        7,
		KnowledgeBaseID: "kb-1",
		Description:     "old summary",
		SummaryStatus:   types.SummaryStatusCompleted,
		CustomMetadata:  types.JSON(`{"region":"Beijing"}`),
	}}
	service := &knowledgeService{
		repo: repo, kbService: metadataUpdateKBService{},
	}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = (&access.KBAccess{
		KnowledgeBase: &types.KnowledgeBase{
			ID:       "kb-1",
			TenantID: 7,
		},
		Caller:            types.CallerFromContext(ctx),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleEditor,
	}).Context(
		ctx,
	)

	err := service.UpdateKnowledge(ctx, &types.Knowledge{
		ID:                   "knowledge-1",
		DescriptionSpecified: true,
		Description:          "updated summary",
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"region":"Beijing"}`, string(repo.knowledge.CustomMetadata))
}
