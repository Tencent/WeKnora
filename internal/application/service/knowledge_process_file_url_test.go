package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/repository"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type fileURLTaskQueue struct {
	interfaces.TaskEnqueuer
	tasks []*asynq.Task
}

type fileURLDocReader struct {
	interfaces.DocumentReader
	request *types.ReadRequest
}

func (r *fileURLDocReader) Read(_ context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	r.request = req
	return &types.ReadResult{MarkdownContent: "# Imported document\n\nOriginal text: 你好."}, nil
}

func (q *fileURLTaskQueue) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	q.tasks = append(q.tasks, task)
	return &asynq.TaskInfo{ID: task.Type()}, nil
}

func TestProcessDocumentPersistsFileURLSource(t *testing.T) {
	const html = "<html><body><h1>Imported document</h1><p>Original text: 你好.</p></body></html>"
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, html)
	}))
	t.Cleanup(remote.Close)

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "knowledge.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Knowledge{}, &types.KnowledgeTag{}, &types.KnowledgeTagRelation{}))
	repo := repository.NewKnowledgeRepository(db)
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 1, Type: types.KnowledgeBaseTypeDocument}
	kbSvc := &inlineLifecycleKBService{kb: kb}
	chunks := &inlineImageChunkRepo{}
	queue := &fileURLTaskQueue{}
	reader := &fileURLDocReader{}
	svc := &knowledgeService{
		repo: repo, kbService: kbSvc, task: queue, chunkRepo: chunks,
		fileSvc: filesvc.NewLocalFileService(t.TempDir(), ""), documentReader: reader,
		tenantRepo:  &inlineImageTenantRepo{tenant: &types.Tenant{ID: kb.TenantID}},
		graphEngine: parentChildGraphRepo{},
	}
	ctx := newCreateKnowledgeFileContext()
	created, err := svc.CreateKnowledgeFromURL(ctx, kb.ID, remote.URL+"/sample.html", "", "html", nil,
		"sample.html", nil, "api", &types.KnowledgeProcessOverrides{SummaryEnabled: processConfigBoolPtr(false)})
	require.NoError(t, err)
	require.Equal(t, "file_url", created.Type)
	require.Empty(t, created.FilePath)
	require.Zero(t, created.FileSize)
	require.Len(t, queue.tasks, 1)
	require.Equal(t, types.TypeDocumentProcess, queue.tasks[0].Type())
	require.NoError(t, svc.ProcessDocument(ctx, queue.tasks[0]))
	require.NotNil(t, reader.request)
	require.Equal(t, html, string(reader.request.FileContent))
	require.NotEmpty(t, chunks.chunks)
	require.Contains(t, chunks.chunks[0].Content, "Original text: 你好.")
	require.Len(t, queue.tasks, 2)
	require.Equal(t, types.TypeKnowledgePostProcess, queue.tasks[1].Type())
	postProcess := &KnowledgePostProcessService{
		knowledgeRepo: repo, kbService: kbSvc, taskEnqueuer: queue,
		chunkRepo: &wikiEnqueueFailureChunkRepo{chunks: chunks.chunks},
	}
	require.NoError(t, postProcess.Handle(ctx, queue.tasks[1]))

	stored, err := repo.GetKnowledgeByID(ctx, kb.TenantID, created.ID)
	require.NoError(t, err)
	require.Equal(t, types.ParseStatusCompleted, stored.ParseStatus)
	assert.NotEmpty(t, stored.FilePath, "completed file_url import did not persist its file path")
	assert.Equal(t, int64(len(html)), stored.FileSize)
	original, name, err := svc.GetKnowledgeFile(ctx, created.ID)
	require.NoError(t, err)
	defer original.Close()
	require.Equal(t, "sample.html", name)
	got, err := io.ReadAll(original)
	require.NoError(t, err)
	require.Equal(t, html, string(got))
}

func TestReparseFileURLRefreshesStoredSource(t *testing.T) {
	const freshHTML = "<p>Updated remote document</p>"
	secutils.SetSSRFWhitelistFromRaw("127.0.0.1")
	t.Cleanup(secutils.ResetSSRFWhitelistForTest)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, freshHTML)
	}))
	t.Cleanup(remote.Close)

	h := newReparseE2EHarness(t)
	ctx := h.writeCtx()
	knowledge := &types.Knowledge{
		ID: "remote-doc", TenantID: h.tenant.ID, KnowledgeBaseID: h.kb.ID,
		Type: "file_url", Source: remote.URL + "/document", FileName: "document", FileType: "html",
		ParseStatus: types.ParseStatusCompleted,
	}
	const initialHTML = "<p>Initial document</p>"
	oldPath, err := h.fileSvc.SaveFile(ctx, newMultipartFileHeader(t, knowledge.FileName, initialHTML), h.tenant.ID, knowledge.ID)
	require.NoError(t, err)
	knowledge.FilePath, knowledge.FileSize = oldPath, int64(len(initialHTML))
	require.NoError(t, h.svc.repo.CreateKnowledge(ctx, knowledge))
	queue := &fileURLTaskQueue{}
	reader := &fileURLDocReader{}
	h.svc.task, h.svc.documentReader = queue, reader

	_, err = h.svc.ReparseKnowledge(ctx, knowledge.ID, nil)
	require.NoError(t, err)
	require.Len(t, queue.tasks, 1)
	require.NoError(t, h.svc.ProcessDocument(ctx, queue.tasks[0]))
	require.NotNil(t, reader.request)
	require.Equal(t, "html", reader.request.FileType)
	require.Equal(t, freshHTML, string(reader.request.FileContent))
	stored, err := h.svc.repo.GetKnowledgeByID(ctx, h.tenant.ID, knowledge.ID)
	require.NoError(t, err)
	require.NotEqual(t, oldPath, stored.FilePath)
	require.Equal(t, int64(len(freshHTML)), stored.FileSize)
	require.Equal(t, knowledge.Source, stored.Source)
	_, _, err = h.catalog.ResolvePath(ctx, oldPath)
	require.Error(t, err)
	_, resource, err := h.catalog.ResolvePath(ctx, stored.FilePath)
	require.NoError(t, err)
	require.NotNil(t, resource)
	require.Nil(t, resource.ExpiresAt)
	handles, err := repository.NewResourceRepository(h.db).ListHandlesByOwner(ctx, types.ResourceOwnerKnowledge,
		[]string{knowledge.ID}, []string{types.ResourceRelationSourceFile})
	require.NoError(t, err)
	require.Equal(t, []string{resource.Handle}, handles)
}
