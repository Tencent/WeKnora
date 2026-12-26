package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type countingPreparedFile struct {
	interfaces.FileService
	reads int
}

func (f *countingPreparedFile) GetFile(context.Context, string) (io.ReadCloser, error) {
	f.reads++
	return io.NopCloser(strings.NewReader("The synthetic handbook is ready.")), nil
}

// Exercise the actual document task and SQL publication path, with only the
// file service and vector provider replaced. Each worker uses a new repository.
func TestProcessDocumentResumesPreparedParse(t *testing.T) {
	for _, failure := range []string{"transient", "deadline", "permanent"} {
		t.Run(failure, func(t *testing.T) {
			testProcessDocumentPreparedParse(t, failure)
		})
	}
}

type deadlinePreparedEngine struct {
	failingIndexEngine
}

func (e *deadlinePreparedEngine) BatchIndex(
	ctx context.Context, _ embedding.Embedder, _ []*types.IndexInfo, _ []types.RetrieverType,
) error {
	<-ctx.Done()
	return ctx.Err()
}

func testProcessDocumentPreparedParse(t *testing.T, failure string) {
	tracker, db := setupSpanTrackerTest(t)
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.Chunk{}, &types.Tenant{}, &types.TaskPendingOp{}))
	sql, err := db.DB()
	require.NoError(t, err)
	sql.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sql.Close() })
	ctx := context.Background()
	k := &types.Knowledge{
		ID: "prepared-knowledge", TenantID: 1, KnowledgeBaseID: "kb-1",
		Type: "file", FileType: "txt", FileName: "fixture.txt", FilePath: "fixture.txt",
		FileHash: "fixture-hash", ParseStatus: types.ParseStatusPending,
	}
	tenant := &types.Tenant{
		ID: 1, Name: "fixture",
		RetrieverEngines: types.RetrieverEngines{Engines: []types.RetrieverEngineParams{{
			RetrieverType:       types.VectorRetrieverType,
			RetrieverEngineType: types.PostgresRetrieverEngineType,
		}}},
	}
	require.NoError(t, db.Create(tenant).Error)
	require.NoError(t, repository.NewKnowledgeRepository(db).CreateKnowledge(ctx, k))
	_, attempt, err := tracker.OpenAttempt(ctx, k.ID, "")
	require.NoError(t, err)
	require.Equal(t, 1, attempt)
	kb := &types.KnowledgeBase{
		ID: k.KnowledgeBaseID, TenantID: 1,
		EmbeddingModelID: "test-embed", IndexingStrategy: types.IndexingStrategy{VectorEnabled: true},
	}
	files := &countingPreparedFile{}
	worker := func(engine interfaces.RetrieveEngineService) *knowledgeService {
		return &knowledgeService{
			repo: repository.NewKnowledgeRepository(db), kbService: &reparseFailureKBService{kb: kb},
			tenantRepo: &inlineImageTenantRepo{tenant: tenant}, fileSvc: files,
			modelService:   parentChildModelService{embedder: parentChildEmbedder{}},
			retrieveEngine: parentChildRetrieveRegistry{engine: engine}, graphEngine: parentChildGraphRepo{},
			spanTracker: tracker, task: parentChildTaskEnqueuer{},
		}
	}
	payload := types.DocumentProcessPayload{
		TenantID: 1, KnowledgeBaseID: kb.ID, KnowledgeID: k.ID, Attempt: attempt,
		FilePath: k.FilePath, FileName: k.FileName, FileType: k.FileType,
	}
	task := asynq.NewTask(types.TypeDocumentProcess, mustMarshalDocumentPayload(t, payload))
	broken := &failingIndexEngine{err: errors.New("temporary indexing failure")}
	var engine interfaces.RetrieveEngineService = broken
	first := types.WithTaskRetryMetadata(ctx, 0, 3)
	if failure == "permanent" {
		broken.err = retriever.ErrPermanentEmbedding
	}
	if failure == "deadline" {
		timed, cancel := context.WithTimeout(first, 3*time.Second)
		defer cancel()
		first = timed
		expiring := &deadlinePreparedEngine{}
		broken = &expiring.failingIndexEngine
		engine = expiring
	}
	err = worker(engine).ProcessDocument(first, task)
	switch failure {
	case "permanent":
		require.NoError(t, err)
	case "deadline":
		require.Error(t, err)
		require.ErrorIs(t, first.Err(), context.DeadlineExceeded)
	default:
		require.ErrorContains(t, err, "temporary indexing failure")
	}
	require.Equal(t, 1, files.reads)
	require.Len(t, broken.retired, 1)
	var count int64
	require.NoError(t, db.Model(&types.Chunk{}).Where("knowledge_id = ?", k.ID).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, db.Model(&types.TaskPendingOp{}).
		Where("scope_id = ? AND task_type = ?", k.ID, "knowledge:prepared_parse").Count(&count).Error)
	if failure == "permanent" {
		require.Zero(t, count, "terminal failures do not leave prepared input")
		failed, readErr := repository.NewKnowledgeRepository(db).GetKnowledgeByID(ctx, 1, k.ID)
		require.NoError(t, readErr)
		require.Equal(t, types.ParseStatusFailed, failed.ParseStatus)
		return
	}
	require.EqualValues(t, 1, count, "interrupted delivery retains prepared input")

	healthy := &parentChildRetrieveEngine{}
	require.NoError(t, worker(healthy).ProcessDocument(types.WithTaskRetryMetadata(ctx, 1, 3), task))
	require.Equal(t, 1, files.reads, "retry must reuse the successful parse")
	require.Len(t, healthy.indexed, 1)
	require.NoError(t, db.Model(&types.Chunk{}).Where("knowledge_id = ?", k.ID).Count(&count).Error)
	require.EqualValues(t, 1, count)
	require.NoError(t, db.Model(&types.TaskPendingOp{}).
		Where("scope_id = ? AND task_type = ?", k.ID, "knowledge:prepared_parse").Count(&count).Error)
	require.Zero(t, count, "publication removes the prepared input")
	require.NoError(t, worker(healthy).ProcessDocument(types.WithTaskRetryMetadata(ctx, 2, 3), task))
	require.Equal(t, 1, files.reads, "published handoff must suppress duplicate delivery")
}

func TestPreparedParseRejectsArtifactResults(t *testing.T) {
	for _, r := range []*types.ReadResult{
		nil,
		{Error: "failed"},
		{MarkdownContent: "![image](external)"},
		{MarkdownContent: "text", ImageRefs: []types.ImageRef{{Filename: "image.png"}}},
		{MarkdownContent: "text", IsAudio: true},
	} {
		require.False(t, eligiblePreparedResult(r))
	}
	require.True(t, eligiblePreparedResult(&types.ReadResult{MarkdownContent: "plain text"}))
}
