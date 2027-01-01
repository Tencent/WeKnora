package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func transferFixture(t *testing.T, operation access.KBTransferOperation) *documentWriteFixture {
	t.Helper()
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.Tenant{}))
	require.NoError(t, f.db.Create(&types.Tenant{ID: 7, Name: "tenant", StorageUsed: 5}).Error)
	require.NoError(
		t,
		f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("parse_status", types.ParseStatusCompleted).Error,
	)
	ctx, err := access.WithKBTransferTask(
		context.Background(),
		f.kbs.values["kb"],
		f.kbs.values["other"],
		7,
		operation,
		"transfer-task",
		false,
	)
	require.NoError(t, err)
	f.ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 7, StorageUsed: 5})
	mr := miniredis.RunT(t)
	f.svc.redisClient = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { require.NoError(t, f.svc.redisClient.Close()) })
	return f
}

func moveTask(t *testing.T, ids []string, mode string) *asynq.Task {
	t.Helper()
	raw, err := json.Marshal(
		types.KnowledgeMovePayload{
			TenantID:     7,
			TaskID:       "transfer-task",
			SourceKBID:   "kb",
			TargetKBID:   "other",
			KnowledgeIDs: ids,
			Mode:         mode,
		},
	)
	require.NoError(t, err)
	return asynq.NewTask(types.TypeKnowledgeMove, raw)
}

type cloneBindingLookup struct {
	*documentKBLookup
	copied bool
}

func (l *cloneBindingLookup) CopyKnowledgeBase(
	_ context.Context, source, target string,
) (*types.KnowledgeBase, *types.KnowledgeBase, error) {
	l.copied = true
	return l.values[source], &types.KnowledgeBase{ID: target, TenantID: 8}, nil
}

func TestProcessKBCloneRejectsDifferentTenants(t *testing.T) {
	for _, mismatch := range []string{"task", "source", "target", "loaded target"} {
		t.Run(mismatch, func(t *testing.T) {
			f := transferFixture(t, access.KBTransferClone)
			lookup := &cloneBindingLookup{documentKBLookup: f.kbs}
			f.svc.kbService = lookup
			payload := types.KBClonePayload{
				TenantID: 7, TaskID: utils.GenerateTaskID("kb_clone", 7, "kb"), SourceID: "kb", TargetID: "other",
			}
			switch mismatch {
			case "task":
				payload.TaskID = utils.GenerateTaskID("kb_clone", 8, "kb")
			case "source":
				lookup.values["kb"].TenantID = 8
			case "target":
				lookup.values["other"].TenantID = 8
			}
			raw, err := json.Marshal(payload)
			require.NoError(t, err)
			err = f.svc.ProcessKBClone(t.Context(), asynq.NewTask(types.TypeKBClone, raw))
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Equal(t, mismatch == "loaded target", lookup.copied)
			require.Zero(t, f.chunkRepo.writes)
			require.Zero(t, f.repo.writes)
			require.Zero(t, f.graph.calls)
		})
	}
}

func TestMoveBatchPreflightHasNoPartialMutations(t *testing.T) {
	for _, ids := range [][]string{{"doc", "missing"}, {"doc", "other-doc"}, {"doc", ""}} {
		t.Run(ids[1], func(t *testing.T) {
			f := transferFixture(t, access.KBTransferMove)
			err := f.svc.ProcessKnowledgeMove(context.Background(), moveTask(t, ids, "reuse_vectors"))
			require.Error(t, err)
			row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusCompleted, row.ParseStatus)
			require.Equal(t, "kb", row.KnowledgeBaseID)
			require.Empty(t, row.Metadata)
			require.Zero(t, f.chunkRepo.writes)
			require.Zero(t, f.graph.calls)
		})
	}
}

func TestMoveRejectsInvalidPairAndModeBeforeWrites(t *testing.T) {
	for _, change := range []string{"tenant", "same KB", "mode", "chunk", "tag"} {
		t.Run(change, func(t *testing.T) {
			f := transferFixture(t, access.KBTransferMove)
			mode := "reuse_vectors"
			switch change {
			case "tenant":
				f.kbs.values["other"].TenantID = 8
			case "same KB":
				f.kbs.values["other"].ID = "kb"
			case "mode":
				mode = "bogus"
			case "chunk":
				require.NoError(
					t,
					f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("knowledge_base_id", "third").Error,
				)
			case "tag":
				require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("tag_id", "tag").Error)
				require.NoError(
					t,
					f.db.Model(&types.KnowledgeTag{}).Where("id = ?", "tag").Update("knowledge_base_id", "other").Error,
				)
			}
			require.Error(t, f.svc.ProcessKnowledgeMove(context.Background(), moveTask(t, []string{"doc"}, mode)))
			row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
			require.NoError(t, err)
			require.Equal(t, types.ParseStatusCompleted, row.ParseStatus)
			require.Empty(t, row.Metadata)
		})
	}
}

type transferFaultRepo struct {
	interfaces.KnowledgeRepository
	failID string
	claims int
}

func (r *transferFaultRepo) DeleteKnowledgeTagRelations(ctx context.Context, id string) error {
	if id == r.failID {
		return errors.New("temporary tag cleanup failure")
	}
	return r.KnowledgeRepository.DeleteKnowledgeTagRelations(ctx, id)
}

func (r *transferFaultRepo) UpdateKnowledgeForTransfer(ctx context.Context, before, after *types.Knowledge) error {
	r.claims++
	return r.KnowledgeRepository.UpdateKnowledgeForTransfer(ctx, before, after)
}

func TestMovePartialFailureResumesAndSkipsCompletedDocuments(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	require.NoError(
		t,
		f.db.Create(
			&types.Knowledge{ID: "second", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusCompleted},
		).Error,
	)
	require.NoError(
		t,
		f.db.Create(
			&types.Chunk{
				ID:              "second-chunk",
				TenantID:        7,
				KnowledgeID:     "second",
				KnowledgeBaseID: "kb",
				ChunkType:       types.ChunkTypeImageOCR,
			},
		).Error,
	)
	fault := &transferFaultRepo{KnowledgeRepository: f.repo, failID: "second"}
	f.svc.repo = fault
	task := moveTask(t, []string{"doc", "doc", "second"}, "reuse_vectors")
	require.ErrorContains(t, f.svc.ProcessKnowledgeMove(context.Background(), task), "temporary tag cleanup failure")
	first, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "other", first.KnowledgeBaseID)
	firstUpdated := first.UpdatedAt
	second, err := f.repo.GetKnowledgeByID(f.ctx, 7, "second")
	require.NoError(t, err)
	require.Equal(t, "kb", second.KnowledgeBaseID)
	state, err := transferState(second)
	require.NoError(t, err)
	require.Equal(t, "moving", state.Phase)
	fault.failID = ""
	require.NoError(t, f.svc.ProcessKnowledgeMove(context.Background(), task))
	first, err = f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, firstUpdated, first.UpdatedAt, "completed item must not be moved again")
	second, err = f.repo.GetKnowledgeByID(f.ctx, 7, "second")
	require.NoError(t, err)
	require.Equal(t, "other", second.KnowledgeBaseID)
	require.Equal(t, types.ParseStatusCompleted, second.ParseStatus)
	progress, err := f.svc.GetKnowledgeMoveProgress(f.ctx, "transfer-task")
	require.NoError(t, err)
	require.Equal(t, 2, progress.Total)
	require.Zero(t, progress.Failed)
	require.Equal(t, types.KBCloneStatusCompleted, progress.Status)
}

type transferQueue struct {
	fail bool
	ids  []string
}

func (q *transferQueue) Enqueue(_ *asynq.Task, options ...asynq.Option) (*asynq.TaskInfo, error) {
	for _, option := range options {
		if option.Type() == asynq.TaskIDOpt {
			q.ids = append(q.ids, option.Value().(string))
		}
	}
	if q.fail {
		return nil, errors.New("queue unavailable")
	}
	return &asynq.TaskInfo{ID: "processing-task"}, nil
}

func TestMoveReparseRetryOnlyReenqueuesAndAccountsOnce(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.NoError(
		t,
		row.SetManualMetadata(types.NewManualKnowledgeMetadata("# content", types.ManualKnowledgeStatusPublish, 1)),
	)
	require.NoError(t, f.repo.UpdateKnowledge(f.ctx, row))
	queue := &transferQueue{fail: true}
	f.svc.task = queue
	task := moveTask(t, []string{"doc"}, "reparse")
	require.ErrorContains(t, f.svc.ProcessKnowledgeMove(context.Background(), task), "queue unavailable")
	row, err = f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "other", row.KnowledgeBaseID)
	require.Zero(t, row.StorageSize)
	cleanupCalls := f.graph.calls
	var tenant types.Tenant
	require.NoError(t, f.db.First(&tenant, 7).Error)
	require.Zero(t, tenant.StorageUsed)
	// A parser may already have written manual metadata before the move's ack.
	meta, err := row.ManualMetadata()
	require.NoError(t, err)
	require.NoError(t, row.SetManualMetadata(meta))
	require.NoError(t, f.repo.UpdateKnowledge(f.ctx, row))
	queue.fail = false
	require.NoError(t, f.svc.ProcessKnowledgeMove(context.Background(), task))
	require.Equal(t, cleanupCalls, f.graph.calls)
	require.Len(t, queue.ids, 2)
	require.Equal(t, queue.ids[0], queue.ids[1])
	require.NoError(t, f.db.First(&tenant, 7).Error)
	require.Zero(t, tenant.StorageUsed)
	row, err = f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	state, err := transferState(row)
	require.NoError(t, err)
	require.Equal(t, "done", state.Phase)
}

type cloneFaultChunks struct {
	interfaces.ChunkRepository
	fail bool
}

func (r *cloneFaultChunks) CreateChunks(ctx context.Context, chunks []*types.Chunk) error {
	if err := r.ChunkRepository.CreateChunks(ctx, chunks); err != nil {
		return err
	}
	if r.fail {
		return errors.New("lost clone acknowledgement")
	}
	return nil
}

func TestCloneRetryReplacesIncompleteCopyWithoutDuplicatingEmptyHashes(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	fault := &cloneFaultChunks{ChunkRepository: f.chunkRepo, fail: true}
	f.svc.chunkRepo = fault
	require.ErrorContains(
		t,
		f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil),
		"lost clone acknowledgement",
	)
	rows, err := f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, types.ParseStatusFailed, rows[0].ParseStatus)
	failedChunks, chunkErr := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, rows[0].ID)
	require.NoError(t, chunkErr)
	require.Empty(t, failedChunks, "a lost create acknowledgement must also be rolled back")
	fault.fail = false
	require.NoError(t, f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil))
	rows, err = f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, types.ParseStatusCompleted, rows[0].ParseStatus)
	id := rows[0].ID
	require.NoError(t, f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil))
	rows, err = f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, id, rows[0].ID)
	var tenant types.Tenant
	require.NoError(t, f.db.First(&tenant, 7).Error)
	require.EqualValues(t, 10, tenant.StorageUsed)
}

func TestCloneCopiesDocumentProfile(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	profile := types.KnowledgeProfile{
		Gist: "Cluster setup guide", Topics: []string{"Kubernetes", "Networking"},
		DocType: "user manual", TypicalQuestion: "How do I set up a cluster?",
	}
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("profile", profile).Error)

	require.NoError(t, f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil))
	rows, err := f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.NotNil(t, rows[0].Profile,
		"the clone must carry the document profile so the target's description can be derived")
	require.Equal(t, profile, *rows[0].Profile)
}

func TestClonePreflightDoesNotDeleteTargetForUnreadySource(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	require.NoError(
		t,
		f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("parse_status", types.ParseStatusProcessing).Error,
	)
	require.Error(t, f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil))
	_, err := f.repo.GetKnowledgeByID(f.ctx, 7, "other-doc")
	require.NoError(t, err)
	require.Zero(t, f.repo.writes)
	require.Zero(t, f.chunkRepo.writes)
}

func TestTransferCheckpointCannotResurrectOrOverwriteChangedDocument(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	before, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	after := *before
	after.StorageSize = 0
	after.KnowledgeBaseID = "other"
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("knowledge_base_id", "third").Error)
	require.Error(t, f.repo.UpdateKnowledgeForTransfer(f.ctx, before, &after))
	var tenant types.Tenant
	require.NoError(t, f.db.First(&tenant, 7).Error)
	require.EqualValues(t, 5, tenant.StorageUsed)
	require.NoError(t, f.db.Where("id = ?", "doc").Delete(&types.Knowledge{}).Error)
	require.Error(t, f.repo.UpdateKnowledgeForTransfer(f.ctx, before, &after))
	_, err = f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.Error(t, err)
}

func TestProcessingTasksRejectOldKnowledgeBaseAfterMove(t *testing.T) {
	for _, taskType := range []string{types.TypeDocumentProcess, types.TypeManualProcess} {
		t.Run(taskType, func(t *testing.T) {
			f := transferFixture(t, access.KBTransferMove)
			require.NoError(
				t,
				f.db.Model(&types.Knowledge{}).
					Where("id = ?", "doc").
					Updates(map[string]any{"knowledge_base_id": "other", "parse_status": types.ParseStatusPending}).
					Error,
			)
			payload, err := json.Marshal(
				types.DocumentProcessPayload{TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb"},
			)
			require.NoError(t, err)
			task := asynq.NewTask(taskType, payload)
			if taskType == types.TypeDocumentProcess {
				err = f.svc.ProcessDocument(context.Background(), task)
			} else {
				err = f.svc.ProcessManualUpdate(context.Background(), task)
			}
			require.ErrorIs(t, err, asynq.SkipRetry)
			require.Zero(t, f.repo.writes)
			require.Zero(t, f.graph.calls)
		})
	}
}

func TestCopyServiceResumesReservedTargetAndRequiresTransferGrant(t *testing.T) {
	repo := newFakeKBRepo()
	repo.rows["src"] = &types.KnowledgeBase{ID: "src", TenantID: 1}
	svc := newPR3KBService(repo, &fakeRegistry{}, &fakeOwnership{})
	_, _, err := svc.CopyKnowledgeBase(ctxWithTenant(1), "src", "")
	require.ErrorIs(t, err, access.ErrForbidden)
	require.Len(t, repo.rows, 1)
	ctx, err := access.WithKBTransferTask(
		context.Background(),
		repo.rows["src"],
		&types.KnowledgeBase{ID: "reserved", TenantID: 1, CreatorID: "creator"},
		1,
		access.KBTransferClone,
		"task",
		true,
	)
	require.NoError(t, err)
	for range 2 {
		_, target, err := svc.CopyKnowledgeBase(ctx, "src", "reserved")
		require.NoError(t, err)
		require.Equal(t, "reserved", target.ID)
		require.Equal(t, "creator", target.CreatorID)
	}
	require.Len(t, repo.rows, 2)
	_, _, err = svc.CopyKnowledgeBase(ctx, "src", "other")
	require.ErrorIs(t, err, access.ErrForbidden)
}

// A copy that creates its destination must index and process documents the
// way the source does. The settings below used to be left out, so the copy
// came up with the default strategy and every feature switched off.
func TestCopyServiceCarriesIndexingStrategyAndFeatureSettings(t *testing.T) {
	repo := newFakeKBRepo()
	source := &types.KnowledgeBase{
		ID: "src", TenantID: 1, Type: types.KnowledgeBaseTypeDocument,
		IndexingStrategy: types.IndexingStrategy{KeywordEnabled: true, WikiEnabled: true, GraphEnabled: true},
		ASRConfig:        types.ASRConfig{Enabled: true, ModelID: "asr-1", Language: "zh"},
		ExtractConfig: &types.ExtractConfig{
			Enabled: true, Text: "extract entities", Tags: []string{"product"},
			Nodes: []*types.GraphNode{{Name: "Product"}},
		},
		WikiConfig:               &types.WikiConfig{SynthesisModelID: "wiki-llm", MaxPagesPerIngest: 12},
		QuestionGenerationConfig: &types.QuestionGenerationConfig{Enabled: true, QuestionCount: 5},
		AutoTagConfig:            &types.AutoTagConfig{Enabled: true, MaxTags: 3},
	}
	repo.rows["src"] = source
	svc := newPR3KBService(repo, &fakeRegistry{}, &fakeOwnership{})
	ctx, err := access.WithKBTransferTask(
		context.Background(),
		source,
		&types.KnowledgeBase{ID: "copy", TenantID: 1},
		1,
		access.KBTransferClone,
		"task",
		true,
	)
	require.NoError(t, err)

	_, target, err := svc.CopyKnowledgeBase(ctx, "src", "copy")
	require.NoError(t, err)
	require.Equal(t, source.IndexingStrategy, target.IndexingStrategy)
	require.Equal(t, source.ASRConfig, target.ASRConfig)
	require.Equal(t, source.ExtractConfig, target.ExtractConfig)
	require.Equal(t, source.WikiConfig, target.WikiConfig)
	require.Equal(t, source.QuestionGenerationConfig, target.QuestionGenerationConfig)
	require.Equal(t, source.AutoTagConfig, target.AutoTagConfig)
	require.NotSame(t, source.ExtractConfig, target.ExtractConfig, "the copy must own its settings")
}

func TestProcessingCannotEnterClaimedMoveBeforeKBBindingChanges(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.NoError(
		t,
		setTransferState(
			row,
			knowledgeTransferState{
				TaskID:    "transfer-task",
				Operation: access.KBTransferMove,
				SourceKB:  "kb",
				TargetKB:  "other",
				SourceID:  "doc",
				Mode:      "reuse_vectors",
				Phase:     "moving",
			},
		),
	)
	row.ParseStatus = types.ParseStatusProcessing
	require.NoError(t, f.repo.UpdateKnowledge(f.ctx, row))
	f.repo.writes = 0
	payload, err := json.Marshal(types.DocumentProcessPayload{TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb"})
	require.NoError(t, err)
	require.ErrorIs(
		t,
		f.svc.ProcessDocument(context.Background(), asynq.NewTask(types.TypeDocumentProcess, payload)),
		asynq.SkipRetry,
	)
	require.Zero(t, f.repo.writes)
	require.Zero(t, f.graph.calls)
}

func TestAdmissionProgressCannotOverwriteFinishedWorker(t *testing.T) {
	f := transferFixture(t, access.KBTransferMove)
	require.NoError(
		t,
		f.svc.saveKnowledgeMoveProgress(
			f.ctx,
			&types.KnowledgeMoveProgress{TaskID: "task", Status: types.KBCloneStatusCompleted, Progress: 100},
		),
	)
	require.NoError(
		t,
		f.svc.SaveKnowledgeMoveProgress(
			f.ctx,
			&types.KnowledgeMoveProgress{TaskID: "task", Status: types.KBCloneStatusPending},
		),
	)
	progress, err := f.svc.GetKnowledgeMoveProgress(f.ctx, "task")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, progress.Status)
	require.Equal(t, 100, progress.Progress)
}

func TestClonePreservesFailedChunkIndexStatus(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	require.NoError(t, f.db.Exec(`CREATE TRIGGER truncate_clone_created_time AFTER INSERT ON knowledges
        BEGIN UPDATE knowledges SET updated_at = strftime('%Y-%m-%d %H:%M:%S', NEW.updated_at) || '+00:00'
        WHERE id = NEW.id; END`).Error)
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("index_status", "failed").Error)
	require.NoError(t, f.svc.executeKnowledgeClone(f.ctx, f.kbs.values["kb"], f.kbs.values["other"], nil))
	rows, err := f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	chunks, err := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, rows[0].ID)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, "failed", chunks[0].IndexStatus)
}

func TestTableSummaryCleanupDoesNotFollowMovedDocument(t *testing.T) {
	f := newDocumentWriteFixture(t)
	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	chunk, err := f.chunkRepo.GetChunkByID(f.ctx, 7, "chunk")
	require.NoError(t, err)
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("knowledge_base_id", "other").Error)
	worker := &DataTableSummaryService{knowledgeService: f.svc, chunkService: f.chunks}
	worker.cleanupOnFailure(
		f.ctx, &extractionResources{knowledge: row}, []*types.Chunk{chunk}, errors.New("index failed"),
	)
	f.requireNoWrites(t)
	current, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.Equal(t, "other", current.KnowledgeBaseID)
	require.Equal(t, row.ParseStatus, current.ParseStatus)
}

// cloneCopyEngine records the chunk mapping CloneChunk hands to CopyIndices.
type cloneCopyEngine struct {
	parentChildRetrieveEngine
	copied map[string]string
}

func (e *cloneCopyEngine) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType, types.KeywordsRetrieverType}
}

func (e *cloneCopyEngine) CopyIndices(
	_ context.Context, _ string, _, chunks map[string]string, _ string, _ int, _ string,
) error {
	e.copied = chunks
	return nil
}

func TestCloneCopiesImageVectorsOnlyIntoKBsThatTakeThem(t *testing.T) {
	for _, targetOn := range []bool{false, true} {
		t.Run(map[bool]string{false: "target off", true: "target on"}[targetOn], func(t *testing.T) {
			t.Setenv("RETRIEVE_DRIVER", "postgres")
			f := transferFixture(t, access.KBTransferClone)
			require.NoError(t, f.db.Create(&types.Chunk{
				ID: "image-vector", TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb",
				ChunkType: types.ChunkTypeImageVector, ParentChunkID: "chunk", Content: "caption",
			}).Error)
			engine := &cloneCopyEngine{}
			f.svc.retrieveEngine = parentChildRetrieveRegistry{engine: engine}
			f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}
			for _, kb := range []*types.KnowledgeBase{f.kbs.values["kb"], f.kbs.values["other"]} {
				kb.EmbeddingModelID = "model"
				kb.IndexingStrategy.VectorEnabled = true
			}
			f.kbs.values["kb"].ImageProcessingConfig.ImageVectorEnabled = true
			f.kbs.values["other"].ImageProcessingConfig.ImageVectorEnabled = targetOn

			src, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
			require.NoError(t, err)
			require.NoError(t, f.svc.cloneKnowledge(f.ctx, src, f.kbs.values["other"]))

			rows, err := f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, "other")
			require.NoError(t, err)
			var dst *types.Knowledge
			for _, row := range rows {
				if row.ID != "other-doc" {
					dst = row
				}
			}
			require.NotNil(t, dst)
			chunks, err := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, dst.ID)
			require.NoError(t, err)
			var kinds []types.ChunkType
			for _, c := range chunks {
				kinds = append(kinds, c.ChunkType)
			}
			require.Contains(t, engine.copied, "chunk")
			if targetOn {
				require.ElementsMatch(t, []types.ChunkType{types.ChunkTypeText, types.ChunkTypeImageVector}, kinds)
				require.Contains(t, engine.copied, "image-vector")
				return
			}
			require.Equal(t, []types.ChunkType{types.ChunkTypeText}, kinds,
				"a knowledge base that did not opt in gets no image vector chunk")
			require.NotContains(t, engine.copied, "image-vector",
				"nor its index row: CopyIndices copies only the rows of mapped chunks")
		})
	}
}

func TestLiteTransferProgressAdmissionRaceAndExpiry(t *testing.T) {
	svc := &knowledgeService{} // redisClient == nil (Lite / Desktop mode)
	ctx := context.Background()

	require.Error(t, svc.saveKBCloneProgress(ctx, nil))
	require.Error(t, svc.SaveKBCloneProgress(ctx, nil))
	require.Error(t, svc.saveKnowledgeMoveProgress(ctx, nil))
	require.Error(t, svc.SaveKnowledgeMoveProgress(ctx, nil))

	_, err := svc.GetKBCloneProgress(ctx, "missing-clone")
	var appErr *werrors.AppError
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, werrors.ErrNotFound, appErr.Code)

	_, err = svc.GetKnowledgeMoveProgress(ctx, "missing-move")
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, werrors.ErrNotFound, appErr.Code)

	// Worker completes before handler's Save*Progress (SetNX) runs: must not clobber.
	require.NoError(t, svc.saveKBCloneProgress(ctx, &types.KBCloneProgress{
		TaskID: "clone-1", Status: types.KBCloneStatusCompleted, Progress: 100, Total: 3, Processed: 3,
	}))
	require.NoError(t, svc.SaveKBCloneProgress(ctx, &types.KBCloneProgress{
		TaskID: "clone-1", Status: types.KBCloneStatusPending, Progress: 0,
	}))
	cloneGot, err := svc.GetKBCloneProgress(ctx, "clone-1")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, cloneGot.Status)
	require.Equal(t, 100, cloneGot.Progress)

	// Mutating returned pointer must not mutate stored snapshot.
	cloneGot.Status = types.KBCloneStatusFailed
	cloneAgain, err := svc.GetKBCloneProgress(ctx, "clone-1")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, cloneAgain.Status)

	require.NoError(t, svc.saveKnowledgeMoveProgress(ctx, &types.KnowledgeMoveProgress{
		TaskID: "move-1", Status: types.KBCloneStatusCompleted, Progress: 100, Total: 2, Processed: 2,
	}))
	require.NoError(t, svc.SaveKnowledgeMoveProgress(ctx, &types.KnowledgeMoveProgress{
		TaskID: "move-1", Status: types.KBCloneStatusPending, Progress: 0,
	}))
	moveGot, err := svc.GetKnowledgeMoveProgress(ctx, "move-1")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, moveGot.Status)
	require.Equal(t, 100, moveGot.Progress)

	// Expired entries return NotFound and can be replaced by Save*Progress.
	svc.memKBCloneProgress.Store("expired-clone", memProgressEntry[types.KBCloneProgress]{
		value:     types.KBCloneProgress{TaskID: "expired-clone", Status: types.KBCloneStatusCompleted},
		expiresAt: time.Now().Add(-time.Minute),
	})
	_, err = svc.GetKBCloneProgress(ctx, "expired-clone")
	require.ErrorAs(t, err, &appErr)
	require.Equal(t, werrors.ErrNotFound, appErr.Code)

	svc.memKnowledgeMoveProgress.Store("expired-move", memProgressEntry[types.KnowledgeMoveProgress]{
		value:     types.KnowledgeMoveProgress{TaskID: "expired-move", Status: types.KBCloneStatusCompleted},
		expiresAt: time.Now().Add(-time.Minute),
	})
	require.NoError(t, svc.SaveKnowledgeMoveProgress(ctx, &types.KnowledgeMoveProgress{
		TaskID: "expired-move", Status: types.KBCloneStatusPending, Total: 4,
	}))
	replaced, err := svc.GetKnowledgeMoveProgress(ctx, "expired-move")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusPending, replaced.Status)
	require.Equal(t, 4, replaced.Total)
}

func liteTransferFixture(t *testing.T, operation access.KBTransferOperation) *documentWriteFixture {
	t.Helper()
	f := newDocumentWriteFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.Tenant{}))
	require.NoError(t, f.db.Create(&types.Tenant{ID: 7, Name: "tenant", StorageUsed: 5}).Error)
	require.NoError(
		t,
		f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("parse_status", types.ParseStatusCompleted).Error,
	)
	ctx, err := access.WithKBTransferTask(
		context.Background(),
		f.kbs.values["kb"],
		f.kbs.values["other"],
		7,
		operation,
		"transfer-task",
		false,
	)
	require.NoError(t, err)
	f.ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 7, StorageUsed: 5})
	return f // f.svc.redisClient remains nil (Lite / Desktop mode)
}

func TestLiteTransferHonorsSyncExecutorRetryMetadata(t *testing.T) {
	f := liteTransferFixture(t, access.KBTransferMove)

	require.NoError(t, f.db.Create(&types.Knowledge{
		ID: "second", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusCompleted,
	}).Error)
	require.NoError(t, f.db.Create(&types.Chunk{
		ID: "second-chunk", TenantID: 7, KnowledgeID: "second", KnowledgeBaseID: "kb",
		ChunkType: types.ChunkTypeText, Content: "second",
	}).Error)

	fault := &transferFaultRepo{KnowledgeRepository: f.repo, failID: "second"}
	f.svc.repo = fault
	task := moveTask(t, []string{"doc", "second"}, "reuse_vectors")

	// Attempt 0 of 2 under SyncTaskExecutor: transient error must keep status
	// "processing" (not prematurely "failed") and leave the failed item retryable.
	attempt0Ctx := types.WithTaskRetryMetadata(context.Background(), 0, 2)
	require.ErrorContains(t, f.svc.ProcessKnowledgeMove(attempt0Ctx, task), "temporary tag cleanup failure")

	midProgress, err := f.svc.GetKnowledgeMoveProgress(f.ctx, "transfer-task")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusProcessing, midProgress.Status)
	require.Equal(t, 2, midProgress.Total)
	require.Equal(t, 1, midProgress.Failed)

	secondAfterAttempt0, err := f.repo.GetKnowledgeByID(f.ctx, 7, "second")
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusProcessing, secondAfterAttempt0.ParseStatus)

	// Attempt 1 of 2 succeeds after transient failure clears.
	fault.failID = ""
	attempt1Ctx := types.WithTaskRetryMetadata(context.Background(), 1, 2)
	require.NoError(t, f.svc.ProcessKnowledgeMove(attempt1Ctx, task))

	doneProgress, err := f.svc.GetKnowledgeMoveProgress(f.ctx, "transfer-task")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, doneProgress.Status)
	require.Equal(t, 100, doneProgress.Progress)
	require.Zero(t, doneProgress.Failed)

	// Final attempt (2 of 2) marks status as failed when retries are exhausted.
	require.NoError(t, f.db.Create(&types.Knowledge{
		ID: "third", TenantID: 7, KnowledgeBaseID: "kb", ParseStatus: types.ParseStatusCompleted,
	}).Error)
	require.NoError(t, f.db.Create(&types.Chunk{
		ID: "third-chunk", TenantID: 7, KnowledgeID: "third", KnowledgeBaseID: "kb",
		ChunkType: types.ChunkTypeText, Content: "third",
	}).Error)
	fault.failID = "third"
	rawFinal, err := json.Marshal(types.KnowledgeMovePayload{
		TenantID: 7, TaskID: "transfer-final-fail", SourceKBID: "kb", TargetKBID: "other",
		KnowledgeIDs: []string{"third"}, Mode: "reuse_vectors",
	})
	require.NoError(t, err)
	finalCtx := types.WithTaskRetryMetadata(context.Background(), 2, 2)
	require.Error(t, f.svc.ProcessKnowledgeMove(finalCtx, asynq.NewTask(types.TypeKnowledgeMove, rawFinal)))

	failedProgress, err := f.svc.GetKnowledgeMoveProgress(f.ctx, "transfer-final-fail")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusFailed, failedProgress.Status)

	// ProcessKBClone retry metadata parity in Lite mode (redisClient == nil).
	cf := liteTransferFixture(t, access.KBTransferClone)
	require.NoError(t, cf.db.AutoMigrate(&types.KnowledgeBase{}))
	for _, kb := range []*types.KnowledgeBase{
		{ID: "kb", TenantID: 7, Name: "src", Type: types.KnowledgeBaseTypeDocument},
		{ID: "other", TenantID: 7, Name: "dst", Type: types.KnowledgeBaseTypeDocument},
	} {
		require.NoError(t, cf.db.Create(kb).Error)
	}
	cf.svc.kbService = NewKnowledgeBaseService(
		repository.NewKnowledgeBaseRepository(cf.db), cf.repo, cf.chunkRepo,
		nil, nil, nil, nil, nil, cf.tenants, cf.files,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	cloneFault := &cloneFaultChunks{ChunkRepository: cf.chunkRepo, fail: true}
	cf.svc.chunkRepo = cloneFault
	rawClone, err := json.Marshal(types.KBClonePayload{
		TenantID: 7, TaskID: "clone-retry-task", SourceID: "kb", TargetID: "other",
	})
	require.NoError(t, err)
	cloneTask := asynq.NewTask(types.TypeKBClone, rawClone)

	require.ErrorContains(t,
		cf.svc.ProcessKBClone(types.WithTaskRetryMetadata(context.Background(), 0, 2), cloneTask),
		"lost clone acknowledgement",
	)
	cloneMid, err := cf.svc.GetKBCloneProgress(cf.ctx, "clone-retry-task")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusProcessing, cloneMid.Status)

	cloneFault.fail = false
	require.NoError(t, cf.svc.ProcessKBClone(types.WithTaskRetryMetadata(context.Background(), 1, 2), cloneTask))
	cloneDone, err := cf.svc.GetKBCloneProgress(cf.ctx, "clone-retry-task")
	require.NoError(t, err)
	require.Equal(t, types.KBCloneStatusCompleted, cloneDone.Status)
	require.Equal(t, 100, cloneDone.Progress)
}

type inlineReparseQueue struct {
	onEnqueue func(task *asynq.Task)
}

func (q *inlineReparseQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	if q.onEnqueue != nil && task.Type() == types.TypeManualProcess {
		q.onEnqueue(task)
	}
	return &asynq.TaskInfo{ID: "inline-reparse"}, nil
}

func TestMoveReparseConcurrentWorkerDoesNotPoisonTransferPhase(t *testing.T) {
	f := liteTransferFixture(t, access.KBTransferMove)
	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.NoError(t, row.SetManualMetadata(
		types.NewManualKnowledgeMetadata("# content", types.ManualKnowledgeStatusPublish, 1),
	))
	require.NoError(t, f.repo.UpdateKnowledge(f.ctx, row))

	// Simulate SyncTaskExecutor's goroutine loading the row while phase is still
	// "reparse_pending", validating it, and saving parse_status="completed" AFTER
	// acknowledgeMovedReparse returns.
	var workerSnapshot *types.Knowledge
	f.svc.task = &inlineReparseQueue{
		onEnqueue: func(_ *asynq.Task) {
			loaded, loadErr := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
			require.NoError(t, loadErr)
			require.NoError(t, validateProcessingKnowledge(loaded, 7, "other", "doc"))
			loaded.ParseStatus = types.ParseStatusProcessing
			require.NoError(t, f.repo.UpdateKnowledge(f.ctx, loaded))
			workerSnapshot = loaded
		},
	}

	require.NoError(t, f.svc.ProcessKnowledgeMove(context.Background(), moveTask(t, []string{"doc"}, "reparse")))
	require.NotNil(t, workerSnapshot)

	// Worker finishes indexing and writes its in-memory struct via full-row Save.
	workerSnapshot.ParseStatus = types.ParseStatusCompleted
	require.NoError(t, f.repo.UpdateKnowledge(f.ctx, workerSnapshot))

	persisted, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	state, err := transferState(persisted)
	require.NoError(t, err)
	require.Equal(t, "done", state.Phase)

	// Moving the document back to the original KB must succeed (not fail with
	// "has an unfinished transfer").
	returnRaw, err := json.Marshal(types.KnowledgeMovePayload{
		TenantID: 7, TaskID: "return-move", SourceKBID: "other", TargetKBID: "kb",
		KnowledgeIDs: []string{"doc"}, Mode: "reuse_vectors",
	})
	require.NoError(t, err)
	returnTask := asynq.NewTask(types.TypeKnowledgeMove, returnRaw)
	require.NoError(t, f.svc.ProcessKnowledgeMove(context.Background(), returnTask))
}
