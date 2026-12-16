package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type orphanTaskKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	row *types.Knowledge
	err error
}

func (r orphanTaskKnowledgeRepo) GetKnowledgeByIDOnly(context.Context, string) (*types.Knowledge, error) {
	return r.row, r.err
}

func (r orphanTaskKnowledgeRepo) GetKnowledgeByID(context.Context, uint64, string) (*types.Knowledge, error) {
	return r.row, r.err
}

type orphanTaskKBService struct {
	interfaces.KnowledgeBaseService
	err error
}

func (s orphanTaskKBService) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, s.err
}

func (s orphanTaskKBService) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, s.err
}

func TestEnrichmentParentReadFailures(t *testing.T) {
	ctx := types.WithExecutionTenant(context.Background(), 7)
	post, err := json.Marshal(types.KnowledgePostProcessPayload{TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc"})
	require.NoError(t, err)
	tag, err := json.Marshal(types.KnowledgeAutoTagPayload{TenantID: 7, KnowledgeBaseID: "kb", KnowledgeID: "doc"})
	require.NoError(t, err)
	transient := errors.New("database unavailable")
	row := &types.Knowledge{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusCompleted}
	for _, tc := range []struct {
		name                string
		row                 *types.Knowledge
		docErr, kbErr, want error
	}{
		{"deleted document", nil, fmt.Errorf("lookup: %w", repository.ErrKnowledgeNotFound), nil, nil},
		{"document read failure", nil, transient, nil, transient},
		{"deleted KB", row, nil, fmt.Errorf("lookup: %w", repository.ErrKnowledgeBaseNotFound), nil},
		{"KB read failure", row, nil, transient, transient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := orphanTaskKnowledgeRepo{row: tc.row, err: tc.docErr}
			kb := orphanTaskKBService{err: tc.kbErr}
			process := KnowledgePostProcessService{knowledgeRepo: repo, kbService: kb}
			autoTag := KnowledgeAutoTagService{knowledgeRepo: repo, kbService: kb}
			service := knowledgeService{
				repo: repo, kbService: kb,
				tenantRepo: &summaryRefreshTenantRepo{tenant: &types.Tenant{ID: 7}},
			}
			require.ErrorIs(t, process.Handle(ctx, asynq.NewTask(types.TypeKnowledgePostProcess, post)), tc.want)
			require.ErrorIs(t, autoTag.Handle(ctx, asynq.NewTask(types.TypeKnowledgeAutoTag, tag)), tc.want)
			require.ErrorIs(t, service.reembedKnowledge(ctx, "doc"), tc.want)
			refresh := asynq.NewTask(types.TypeSummaryGeneration, mustWriteJSON(t, types.SummaryGenerationPayload{
				TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb", Refresh: true,
			}))
			require.ErrorIs(t, service.ProcessSummaryGeneration(ctx, refresh), tc.want)
		})
	}
}

func TestPostProcessStopsBeforeKBLookupForAbortedKnowledge(t *testing.T) {
	for _, status := range []string{types.ParseStatusCancelled, types.ParseStatusDeleting} {
		t.Run(status, func(t *testing.T) {
			service, repo := newWikiEnqueueTestService(
				"doc", &wikiEnqueueFailurePendingRepo{}, &wikiEnqueueFailureTaskQueue{},
			)
			repo.knowledge.ParseStatus = status
			service.kbService = orphanTaskKBService{err: errors.New("unexpected KB lookup")}
			require.NoError(t, service.Handle(context.Background(), newWikiEnqueuePostProcessTask(t, "doc")))
			require.Zero(t, repo.expectedSubtasks)
		})
	}
}

func TestReparseScopeOnlyStopsRetriesForMissingKB(t *testing.T) {
	f := newDocumentWriteFixture(t)
	payload := types.KnowledgeListReparsePayload{
		TenantID: 7, KnowledgeBaseID: "kb", KnowledgeIDs: []string{"doc"},
	}
	f.kbs.err = fmt.Errorf("lookup: %w", repository.ErrKnowledgeBaseNotFound)
	_, _, err := f.svc.reparseTaskScope(f.ctx, payload)
	require.ErrorIs(t, err, asynq.SkipRetry)
	f.kbs.err = errors.New("database down")
	_, _, err = f.svc.reparseTaskScope(f.ctx, payload)
	require.ErrorIs(t, err, f.kbs.err)
	require.NotErrorIs(t, err, asynq.SkipRetry)
}

func TestTableSummaryStopsWhenAbortedOrKBDeleted(t *testing.T) {
	f := newDocumentWriteFixture(t)
	worker := &DataTableSummaryService{knowledgeService: f.svc, knowledgeBaseService: f.kbs}
	task := tableSummaryTask(t, 7, "doc")
	for _, status := range []string{types.ParseStatusCancelled, types.ParseStatusDeleting} {
		require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("parse_status", status).Error)
		f.kbs.err = errors.New("unexpected KB read")
		require.NoError(t, worker.Handle(f.ctx, task))
	}
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").
		Update("parse_status", types.ParseStatusProcessing).Error)
	f.kbs.err = fmt.Errorf("lookup: %w", repository.ErrKnowledgeBaseNotFound)
	require.NoError(t, worker.Handle(f.ctx, task))
}

func TestReembedWindowStopsWhenParentDisappears(t *testing.T) {
	chunks := reembedChunks(reembedWindow + 1)
	repo := &reembedChunkRepo{current: map[string]*types.Chunk{chunks[0].ID: chunks[0]}}
	svc := &knowledgeService{chunkRepo: repo}
	err := svc.reembedWindows(context.Background(), 7, chunks, func([]*types.Chunk) error {
		return fmt.Errorf("reload: %w", repository.ErrKnowledgeNotFound)
	})
	require.NoError(t, err)
	require.Len(t, repo.lookups, 1)
}

func TestAutoTagStopsWhenAttemptChanges(t *testing.T) {
	for _, first := range []int{1, 2} {
		f := newAutoTagFixture(t, `{"matches":[{"index":1,"confidence":0.9}]}`)
		f.service.spanTracker = newAttemptTracker(first, 2)
		require.NoError(t, f.handle(t))
		require.Empty(t, f.repo.added)
		require.Equal(t, first == 1, len(f.chatModel.messages) > 0)
	}
}

func TestDeleteTaskKBDisappearanceDoesNotRetry(t *testing.T) {
	f := newDocumentWriteFixture(t)
	task := deleteDocumentTask(t, types.KnowledgeListDeletePayload{
		TenantID: 7, KnowledgeBaseID: "kb", KnowledgeIDs: []string{"doc"},
	})
	f.kbs.err = fmt.Errorf("lookup: %w", repository.ErrKnowledgeBaseNotFound)
	require.NoError(t, f.svc.ProcessKnowledgeListDelete(f.ctx, task))
	f.kbs.err = errors.New("database down")
	require.ErrorIs(t, f.svc.ProcessKnowledgeListDelete(f.ctx, task), f.kbs.err)
}
