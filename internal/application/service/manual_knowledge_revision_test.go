package service

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type revisionKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	k     *types.Knowledge
	reads int
	saved *types.Knowledge
}

func (r *revisionKnowledgeRepo) SaveManualKnowledgeRevision(_ context.Context, k *types.Knowledge, _ int) error {
	r.saved = k
	return nil
}

func (r *revisionKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return r.k, nil
}

func (r *revisionKnowledgeRepo) GetKnowledgeByID(context.Context, uint64, string) (*types.Knowledge, error) {
	return r.k, nil
}

func (r *revisionKnowledgeRepo) ListManualKnowledgeRevisions(
	context.Context, uint64, string, int, int,
) ([]types.ManualKnowledgeRevision, error) {
	r.reads++
	return []types.ManualKnowledgeRevision{{Version: 3}, {Version: 2}}, nil
}

func (r *revisionKnowledgeRepo) GetManualKnowledgeRevision(
	context.Context, uint64, string, int,
) (*types.ManualKnowledgeRevision, error) {
	r.reads++
	return &types.ManualKnowledgeRevision{Version: 2, Content: "stored source"}, nil
}

type revisionKBService struct {
	interfaces.KnowledgeBaseService
}

func (revisionKBService) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return &types.KnowledgeBase{ID: "kb", TenantID: 7}, nil
}

func revisionReadFixture() (*knowledgeService, *revisionKnowledgeRepo, context.Context) {
	repo := &revisionKnowledgeRepo{k: &types.Knowledge{
		ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: types.KnowledgeTypeManual,
	}}
	svc := &knowledgeService{repo: repo, kbService: revisionKBService{}}
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 7, Role: types.TenantRoleViewer})
	return svc, repo, ctx
}

func TestManualRevisionReadsRequireCurrentParentAndAPIKeyScope(t *testing.T) {
	svc, repo, ctx := revisionReadFixture()
	page, err := svc.ListManualKnowledgeRevisions(ctx, "doc", 0, 1)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, 3, page.NextCursor)
	_, err = svc.GetManualKnowledgeRevision(ctx, "doc", 2)
	require.NoError(t, err)
	before := repo.reads
	foreign := types.WithCaller(ctx, types.Caller{TenantID: 8, Role: types.TenantRoleViewer})
	_, err = svc.GetManualKnowledgeRevision(foreign, "doc", 2)
	require.Error(t, err)
	_, err = svc.ListManualKnowledgeRevisions(foreign, "doc", 0, 20)
	require.Error(t, err)
	narrowed := types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{KnowledgeBaseIDs: types.StringArray{"other"}})
	_, err = svc.GetManualKnowledgeRevision(narrowed, "doc", 2)
	require.Error(t, err)
	require.Equal(t, before, repo.reads, "denied requests must not read snapshots")
}

func TestManualRevisionUpdateRejectsEditorBaseVersionBeforeWriting(t *testing.T) {
	svc, repo, ctx := revisionReadFixture()
	require.NoError(t, repo.k.SetManualMetadata(types.NewManualKnowledgeMetadata("Current", "draft", 2)))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 7})
	grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: types.CallerFromContext(ctx)},
		&types.KnowledgeBase{ID: "kb", TenantID: 7}, types.OrgRoleEditor, nil, nil)
	require.NoError(t, err)
	ctx = grant.Context(ctx)
	base := 1
	_, err = svc.UpdateManualKnowledge(ctx, "doc", &types.ManualKnowledgePayload{
		Title: "Runbook", Content: "Stale edit", Status: "draft", BaseVersion: &base,
	})
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusConflict, appErr.HTTPCode)
	meta, err := repo.k.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, "Current", meta.Content)
}

func TestManualRevisionStorageConflictMapsToHTTPConflict(t *testing.T) {
	svc := &knowledgeService{repo: conflictRevisionRepo{}}
	err := svc.saveManualRevision(context.Background(), &types.Knowledge{}, 1)
	var appErr *apperrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, http.StatusConflict, appErr.HTTPCode)
}

func TestManualRevisionTitleEditPreservesProcessMetadata(t *testing.T) {
	svc, repo, ctx := revisionReadFixture()
	require.NoError(t, repo.k.SetManualMetadata(types.NewManualKnowledgeMetadata("Current", "draft", 2)))
	fields, err := repo.k.Metadata.Map()
	require.NoError(t, err)
	fields["process_overrides"] = map[string]any{"enable_summary": false}
	encoded, err := json.Marshal(fields)
	require.NoError(t, err)
	repo.k.Metadata = types.JSON(encoded)
	grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: types.CallerFromContext(ctx)},
		&types.KnowledgeBase{ID: "kb", TenantID: 7}, types.OrgRoleEditor, nil, nil)
	require.NoError(t, err)
	require.NoError(t, svc.UpdateKnowledge(grant.Context(ctx), &types.Knowledge{ID: "doc", Title: "Renamed"}))
	require.NotNil(t, repo.saved)
	saved, err := repo.saved.Metadata.Map()
	require.NoError(t, err)
	require.Equal(t, map[string]any{"enable_summary": false}, saved["process_overrides"])
	meta, err := repo.saved.ManualMetadata()
	require.NoError(t, err)
	require.Equal(t, "Current", meta.Content)
	require.Equal(t, 3, meta.Version)
}

type conflictRevisionRepo struct{ interfaces.KnowledgeRepository }

func (conflictRevisionRepo) SaveManualKnowledgeRevision(context.Context, *types.Knowledge, int) error {
	return repository.ErrManualKnowledgeConflict
}
