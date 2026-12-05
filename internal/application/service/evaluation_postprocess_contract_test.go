package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/evaluation/runs"
	"github.com/Tencent/WeKnora/internal/testutil/feishulegacy"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type evaluationPostprocessKB struct {
	interfaces.KnowledgeBaseService
	kb *types.KnowledgeBase
}

func (s evaluationPostprocessKB) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

func (s evaluationPostprocessKB) GetKnowledgeBaseByIDOnly(context.Context, string) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

type evaluationPostprocessQueue struct{ calls int }

func (q *evaluationPostprocessQueue) Enqueue(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	q.calls++
	return &asynq.TaskInfo{ID: "unscoped-worker"}, nil
}

type evaluationPostprocessCancelRepo struct {
	interfaces.KnowledgeRepository
	db *gorm.DB
}

func (r evaluationPostprocessCancelRepo) CompleteProcessingWithoutSubtasks(
	ctx context.Context, id string,
) (bool, error) {
	if err := r.db.WithContext(ctx).Model(&types.Knowledge{}).Where("id=?", id).
		Update("parse_status", types.ParseStatusCancelled).Error; err != nil {
		return false, err
	}
	return r.KnowledgeRepository.CompleteProcessingWithoutSubtasks(ctx, id)
}

// Uses only APIs already present at991e952 so the identical test demonstrates
// the missing synchronous handoff without running a second worker environment.
func TestEvaluationCorpusPostprocessKeepsInternalScope(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			dialect := sqlite.Open(filepath.Join(t.TempDir(), "handoff.db"))
			if backend == "postgres" {
				dialect = postgres.Open(feishulegacy.PrivateDSN(t))
			}
			db, err := gorm.Open(dialect, &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}))
			require.NoError(t, db.Exec("CREATE TABLE evaluation_runs(tenant_id BIGINT,kb_id TEXT)").Error)
			db, err = types.EnableEvaluationCorpusGuards(db)
			require.NoError(t, err)
			kb := &types.KnowledgeBase{ID: "isolated-kb", TenantID: 1, Type: "evaluation", IsTemporary: true}
			require.NoError(t, db.Create(kb).Error)
			repo := repository.NewKnowledgeRepository(db)
			chunks := repository.NewChunkRepository(db)
			for _, test := range []struct {
				name      string
				status    string
				explicit  bool
				wantError bool
				noQueue   bool
				pending   int
				cancelCAS bool
			}{
				{name: "complete", status: types.ParseStatusProcessing, explicit: true},
				{name: "without-queue", status: types.ParseStatusProcessing, explicit: true, noQueue: true},
				{name: "cancelled", status: types.ParseStatusCancelled, explicit: true, wantError: true},
				{name: "pending-not-persisted", status: types.ParseStatusPending, explicit: true, wantError: true},
				{name: "unsafe-derived-default", status: types.ParseStatusProcessing, wantError: true},
				{
					name: "outstanding-tasks", status: types.ParseStatusProcessing,
					explicit: true, pending: 2, wantError: true,
				},
				{
					name: "cancel-at-cas", status: types.ParseStatusProcessing,
					explicit: true, cancelCAS: true, wantError: true,
				},
			} {
				t.Run(test.name, func(t *testing.T) {
					knowledge := &types.Knowledge{
						ID: "document-" + test.name, TenantID: 1, KnowledgeBaseID: kb.ID,
						Type: "passage", ParseStatus: test.status, EnableStatus: "enabled",
						PendingSubtasksCount: test.pending,
					}
					if test.explicit {
						off := false
						require.NoError(t, knowledge.SetProcessOverrides(&types.KnowledgeProcessOverrides{
							SummaryEnabled: &off, GraphEnabled: &off, EnableMultimodel: &off, ImageAttrsEnabled: &off,
							QuestionGenerationConfig: &types.QuestionGenerationConfig{Enabled: false},
						}))
					}
					require.NoError(t, db.Create(knowledge).Error)
					chunk := &types.Chunk{
						ID: "chunk-" + test.name, TenantID: 1, KnowledgeBaseID: kb.ID,
						KnowledgeID: knowledge.ID, Content: "R1 | code 00123 | rate 12.50%",
						ChunkType: types.ChunkTypeText, IsEnabled: true,
					}
					require.NoError(t, db.Create(chunk).Error)
					queue := &evaluationPostprocessQueue{}
					svc := &knowledgeService{
						repo: repo, chunkRepo: chunks, kbService: evaluationPostprocessKB{kb: kb}, task: queue,
					}
					if test.noQueue {
						svc.task = nil
					}
					if test.cancelCAS {
						svc.repo = evaluationPostprocessCancelRepo{KnowledgeRepository: repo, db: db}
					}
					ctx := types.WithEvaluationCorpusAccess(types.WithExecutionTenant(t.Context(), 1), 1, kb.ID)
					_, err := repo.GetKnowledgeByIDOnly(types.WithExecutionTenant(t.Context(), 1), knowledge.ID)
					require.Error(t, err, "ordinary queued workers must not inherit internal corpus access")
					err = svc.enqueueKnowledgePostProcessTask(ctx, knowledge)
					if test.wantError {
						require.Error(t, err, "unsafe or cancelled corpus cannot be acknowledged")
					} else {
						require.NoError(t, err)
					}
					require.Zero(t, queue.calls, "evaluation postprocess must not escape its opaque scope")
					stored, err := repo.GetKnowledgeByID(ctx, 1, knowledge.ID)
					require.NoError(t, err)
					if !test.wantError {
						require.Equal(t, types.ParseStatusCompleted, stored.ParseStatus,
							"real zero-enrichment completion CAS must finish before the evaluator continues")
						require.Equal(t, stored.ParseStatus, knowledge.ParseStatus)
					} else if test.cancelCAS {
						require.Equal(t, types.ParseStatusCancelled, stored.ParseStatus,
							"completion CAS cannot undo cancellation")
					} else {
						require.Equal(t, test.status, stored.ParseStatus)
						require.Equal(t, test.pending, stored.PendingSubtasksCount)
					}
				})
			}
			t.Run("whole-sync-api", func(t *testing.T) {
				model := &evaluationScopeEmbedder{}
				storage := &evaluationScopeRepository{}
				engine := retriever.NewKVHybridRetrieveEngine(storage, types.PostgresRetrieverEngineType)
				registry := evaluationScopeRegistry{parentChildRetrieveRegistry{engine: engine}}
				tenant := &types.Tenant{ID: 1}
				tenant.RetrieverEngines = types.RetrieverEngines{Engines: []types.RetrieverEngineParams{
					{
						RetrieverEngineType: types.PostgresRetrieverEngineType,
						RetrieverType:       types.KeywordsRetrieverType,
					},
					{RetrieverEngineType: types.PostgresRetrieverEngineType, RetrieverType: types.VectorRetrieverType},
				}}
				ctx := types.WithEvaluationCorpusAccess(types.WithExecutionTenant(t.Context(), 1), 1, kb.ID)
				ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
				ctx = context.WithValue(ctx, evaluationRunKey{}, &evaluationRunBinding{
					row: &runs.Run{TenantID: 1, KBID: kb.ID}, config: interfaces.EvaluationRunConfig{Mode: "bm25"},
				})
				localKB := *kb
				localKB.EmbeddingModelID = "fixture-model"
				localKB.IndexingStrategy = types.IndexingStrategy{KeywordEnabled: true}
				svc := &knowledgeService{
					repo: repo, chunkRepo: chunks, kbService: evaluationPostprocessKB{kb: &localKB},
					modelService: parentChildModelService{embedder: model}, retrieveEngine: registry,
					ownership: evaluationScopeOwnership{}, graphEngine: parentChildGraphRepo{},
					tenantRepo: parentChildTenantRepo{},
				}
				const text = "R1 | code 00123 | rate 12.50%"
				knowledge, err := svc.CreateKnowledgeFromPassageSync(ctx, kb.ID, []string{text, text}, "")
				require.NoError(t, err)
				require.NotNil(t, knowledge)
				require.Equal(t, types.ParseStatusCompleted, knowledge.ParseStatus,
					"actual sync passage API must return the persisted completed state")
				stored, err := repo.GetKnowledgeByID(ctx, 1, knowledge.ID)
				require.NoError(t, err)
				require.Equal(t, types.ParseStatusCompleted, stored.ParseStatus)
				require.Zero(t, stored.PendingSubtasksCount)
				require.Zero(t, model.calls.Load(),
					"BM25 completion must not invoke an embedding or enrichment provider")
				require.Len(t, storage.rows, 2)
				storedChunks, err := chunks.ListChunksByKnowledgeID(ctx, 1, knowledge.ID)
				require.NoError(t, err)
				require.Len(t, storedChunks, 2)
				for _, chunk := range storedChunks {
					require.Equal(t, text, chunk.Content)
				}
			})
		})
	}
}
