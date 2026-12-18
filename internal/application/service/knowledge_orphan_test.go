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
	kb  *types.KnowledgeBase
	err error
}

func (s orphanTaskKBService) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return nil, s.err
}

func (s orphanTaskKBService) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, s.err
}

func TestEnrichmentParentRetryPreservesCounter(t *testing.T) {
	transient := errors.New("database temporarily unavailable")
	for _, tc := range []struct {
		name                string
		docErr, kbErr, want error
	}{
		{"document removed", fmt.Errorf("lookup: %w", repository.ErrKnowledgeNotFound), nil, nil},
		{"document unavailable", transient, nil, transient},
		{"KB removed", nil, fmt.Errorf("lookup: %w", repository.ErrKnowledgeBaseNotFound), nil},
		{"KB unavailable", nil, transient, transient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			counter := &graphReleaseCounter{}
			s := knowledgeService{
				config: newQuestionBudgetService().config,
				repo:   orphanTaskKnowledgeRepo{KnowledgeRepository: counter, err: tc.docErr},
				kbService: orphanTaskKBService{
					kb: &types.KnowledgeBase{ID: "kb", SummaryModelID: "model"}, err: tc.kbErr,
				},
			}
			run := func(retry int) {
				ctx := types.WithTaskRetryMetadata(context.Background(), retry, 3)
				summary := asynq.NewTask(types.TypeSummaryGeneration, mustWriteJSON(t, types.SummaryGenerationPayload{
					TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb",
				}))
				require.ErrorIs(t, s.ProcessSummaryGeneration(ctx, summary), tc.want)
				for _, ids := range [][]string{nil, {"chunk"}} {
					question := questionGenerationTask(t, types.QuestionGenerationPayload{
						TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb", ChunkIDs: ids,
					})
					require.ErrorIs(t, s.ProcessQuestionGeneration(ctx, question), tc.want)
				}
			}
			run(0)
			if tc.want != nil {
				require.Zero(t, counter.released)
				run(3)
			}
			require.Equal(t, 3, counter.released)
		})
	}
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

type questionReadFailureRepo struct {
	interfaces.ChunkRepository
	err error
}

func (r questionReadFailureRepo) GetChunkByID(context.Context, uint64, string) (*types.Chunk, error) {
	return nil, r.err
}

func TestQuestionBatchRetriesTemporaryChunkReadFailure(t *testing.T) {
	h := newReparseE2EHarness(t)
	doc := &types.Knowledge{
		ID: "qdoc", TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		ParseStatus: types.ParseStatusFinalizing, PendingSubtasksCount: 1,
	}
	require.NoError(t, h.db.Create(doc).Error)
	model := &budgetCaptureChatModel{}
	h.svc.modelService = questionTaskModels{h.models, model}
	h.svc.config = newQuestionBudgetService().config
	require.NoError(t, h.db.Model(h.kb).UpdateColumn("summary_model_id", model.GetModelID()).Error)
	// Enrichment is skipped on KBs that did not opt in; this test needs the
	// batch to reach the chunk read so the transient error can surface.
	require.NoError(t, h.db.Model(h.kb).UpdateColumn("question_generation_config",
		&types.QuestionGenerationConfig{Enabled: true, QuestionCount: 2}).Error)
	task := questionGenerationTask(t, types.QuestionGenerationPayload{
		TenantID: doc.TenantID, KnowledgeBaseID: h.kb.ID, KnowledgeID: doc.ID, ChunkIDs: []string{"chunk"},
	})
	ctx := types.WithTaskRetryMetadata(context.Background(), 0, 3)
	base := h.svc.chunkRepo
	transient := errors.New("read timeout")
	h.svc.chunkRepo = questionReadFailureRepo{base, transient}
	require.ErrorIs(t, h.svc.ProcessQuestionGeneration(ctx, task), transient)
	saved, err := h.svc.repo.GetKnowledgeByID(ctx, doc.TenantID, doc.ID)
	require.NoError(t, err)
	require.Equal(t, 1, saved.PendingSubtasksCount)
	h.svc.chunkRepo = base
	require.NoError(t, h.svc.ProcessQuestionGeneration(ctx, task))
	saved, err = h.svc.repo.GetKnowledgeByID(ctx, doc.TenantID, doc.ID)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusCompleted, saved.ParseStatus)
	require.Empty(t, model.options)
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
