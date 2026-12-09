package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime/multipart"
	"net/http/httptest"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type createKnowledgeFileRepoStub struct {
	interfaces.KnowledgeRepository

	createCalls      int
	createErr        error
	createdKnowledge *types.Knowledge
	writeCtx         context.Context
}

func (r *createKnowledgeFileRepoStub) CheckKnowledgeExists(
	ctx context.Context,
	tenantID uint64,
	kbID string,
	params *types.KnowledgeCheckParams,
) (bool, *types.Knowledge, error) {
	return false, nil, nil
}

func (r *createKnowledgeFileRepoStub) CreateKnowledge(ctx context.Context, knowledge *types.Knowledge) error {
	r.createCalls++
	r.writeCtx = ctx
	copied := *knowledge
	r.createdKnowledge = &copied
	return r.createErr
}

// GetKnowledgeTags is invoked by setAndAttachKnowledgeTags after create even
// when no tags were supplied; a fresh knowledge has none, so return empty.
func (r *createKnowledgeFileRepoStub) GetKnowledgeTags(
	ctx context.Context,
	knowledgeIDs []string,
) (map[string][]*types.KnowledgeTag, error) {
	return map[string][]*types.KnowledgeTag{}, nil
}

type createKnowledgeFileKBServiceStub struct {
	interfaces.KnowledgeBaseService

	kb *types.KnowledgeBase
}

func (s *createKnowledgeFileKBServiceStub) GetKnowledgeBaseByID(
	ctx context.Context,
	id string,
) (*types.KnowledgeBase, error) {
	return s.kb, nil
}

type createKnowledgeFileServiceStub struct {
	saveErr              error
	saveCalls            int
	savedWithKnowledgeID string
	deleteCalls          int
	deletedPath          string
}

func (s *createKnowledgeFileServiceStub) CheckConnectivity(ctx context.Context) error {
	return nil
}

func (s *createKnowledgeFileServiceStub) SaveFile(
	ctx context.Context,
	file *multipart.FileHeader,
	tenantID uint64,
	knowledgeID string,
) (string, error) {
	s.saveCalls++
	s.savedWithKnowledgeID = knowledgeID
	if s.saveErr != nil {
		return "", s.saveErr
	}
	return "stored/" + knowledgeID, nil
}

func (s *createKnowledgeFileServiceStub) SaveBytes(
	ctx context.Context,
	data []byte,
	tenantID uint64,
	fileName string,
	temp bool,
) (string, error) {
	return "", errors.New("not implemented")
}

func (s *createKnowledgeFileServiceStub) GetFile(ctx context.Context, filePath string) (io.ReadCloser, error) {
	return nil, errors.New("not implemented")
}

func (s *createKnowledgeFileServiceStub) GetFileURL(ctx context.Context, filePath string) (string, error) {
	return "", errors.New("not implemented")
}

func (s *createKnowledgeFileServiceStub) DeleteFile(ctx context.Context, filePath string) error {
	s.deleteCalls++
	s.deletedPath = filePath
	return nil
}

func (s *createKnowledgeFileServiceStub) CopyFile(ctx context.Context, srcPath string, tenantID uint64, knowledgeID string) (string, error) {
	return "", errors.New("not implemented")
}

type createKnowledgeTaskEnqueuerStub struct {
	calls int
}

func (s *createKnowledgeTaskEnqueuerStub) Enqueue(
	task *asynq.Task,
	opts ...asynq.Option,
) (*asynq.TaskInfo, error) {
	s.calls++
	return &asynq.TaskInfo{ID: "task-1", Queue: "default"}, nil
}

func TestCreateKnowledgeFromFileDoesNotPersistWhenStorageSaveFails(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{}
	fileSvc := &createKnowledgeFileServiceStub{saveErr: errors.New("storage unavailable")}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   fileSvc,
	}

	knowledge, err := svc.CreateKnowledgeFromFile(
		newCreateKnowledgeFileContext(),
		"kb-1",
		newMultipartFileHeader(t, "doc.txt", "hello"),
		nil,
		nil,
		"",
		nil,
		"",
		nil,
	)

	require.Error(t, err)
	require.Nil(t, knowledge)
	require.Equal(t, 1, fileSvc.saveCalls)
	require.Zero(t, repo.createCalls)
}

func TestCreateKnowledgeFromFilePersistsStoredFilePathOnCreate(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{}
	fileSvc := &createKnowledgeFileServiceStub{}
	task := &createKnowledgeTaskEnqueuerStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   fileSvc,
		task:      task,
	}

	knowledge, err := svc.CreateKnowledgeFromFile(
		newCreateKnowledgeFileContext(),
		"kb-1",
		newMultipartFileHeader(t, "doc.txt", "hello"),
		nil,
		nil,
		"",
		nil,
		"",
		nil,
	)

	require.NoError(t, err)
	require.NotNil(t, knowledge)
	require.Equal(t, 1, fileSvc.saveCalls)
	require.NotEmpty(t, fileSvc.savedWithKnowledgeID)
	require.Equal(t, fileSvc.savedWithKnowledgeID, knowledge.ID)
	require.Equal(t, 1, repo.createCalls)
	require.NotNil(t, repo.createdKnowledge)
	require.Equal(t, "stored/"+knowledge.ID, repo.createdKnowledge.FilePath)
	require.Equal(t, 1, task.calls)
}

// Datasource sync deletes the previous knowledge for an external_id before
// calling CreateKnowledgeFromFile. Early JSON rejection here would leave a
// gap (old gone, nothing created). Malformed .json must still create a row
// and fail later in async parse — HTTP upload rejects via the handler instead.
func TestCreateKnowledgeFromFileAcceptsInvalidJSONForAsyncParse(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{}
	fileSvc := &createKnowledgeFileServiceStub{}
	task := &createKnowledgeTaskEnqueuerStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   fileSvc,
		task:      task,
	}

	knowledge, err := svc.CreateKnowledgeFromFile(
		newCreateKnowledgeFileContext(),
		"kb-1",
		newMultipartFileHeader(t, "bad.json", "{\n// comment\n\"a\": 1\n}"),
		map[string]string{"datasource_id": "ds-1", "external_id": "ext-1"},
		nil,
		"bad.json",
		nil,
		"notion",
		nil,
	)

	require.NoError(t, err)
	require.NotNil(t, knowledge)
	require.Equal(t, 1, repo.createCalls)
	require.Equal(t, 1, task.calls)
}

func TestCreateKnowledgeFromImageFallsBackWhenLegacyStorageConfigIsIncomplete(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{}
	fileSvc := &createKnowledgeFileServiceStub{}
	task := &createKnowledgeTaskEnqueuerStub{}
	kb := &types.KnowledgeBase{
		ID:        "kb-1",
		VLMConfig: types.VLMConfig{Enabled: true, ModelID: "vlm-1"},
	}
	kb.SetStorageProvider("cos")
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: kb},
		fileSvc:   fileSvc,
		task:      task,
	}
	ctx := context.WithValue(newCreateKnowledgeFileContext(), types.TenantInfoContextKey, &types.Tenant{
		StorageEngineConfig: &types.StorageEngineConfig{
			DefaultProvider: "cos",
			COS:             &types.COSEngineConfig{SecretID: "incomplete"},
		},
	})

	knowledge, err := svc.CreateKnowledgeFromFile(
		ctx,
		"kb-1",
		newMultipartFileHeader(t, "image.png", "image bytes"),
		nil,
		nil,
		"",
		nil,
		"",
		nil,
	)

	require.NoError(t, err)
	require.NotNil(t, knowledge)
	require.Equal(t, 1, fileSvc.saveCalls)
	require.Equal(t, 1, repo.createCalls)
	require.Equal(t, 1, task.calls)
}

func TestCreateKnowledgeFromFileDeletesStoredFileWhenCreateFails(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{createErr: errors.New("database unavailable")}
	fileSvc := &createKnowledgeFileServiceStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   fileSvc,
	}

	knowledge, err := svc.CreateKnowledgeFromFile(
		newCreateKnowledgeFileContext(),
		"kb-1",
		newMultipartFileHeader(t, "doc.txt", "hello"),
		nil,
		nil,
		"",
		nil,
		"",
		nil,
	)

	require.EqualError(t, err, "database unavailable")
	require.Nil(t, knowledge)
	require.Equal(t, 1, fileSvc.saveCalls)
	require.Equal(t, 1, repo.createCalls)
	require.Equal(t, 1, fileSvc.deleteCalls)
	require.Equal(t, "stored/"+fileSvc.savedWithKnowledgeID, fileSvc.deletedPath)
}

func TestCreateKnowledgeFromFile_PersistsProcessOverrides(t *testing.T) {
	t.Parallel()

	repo := &createKnowledgeFileRepoStub{}
	fileSvc := &createKnowledgeFileServiceStub{}
	task := &createKnowledgeTaskEnqueuerStub{}
	svc := &knowledgeService{
		repo:      repo,
		kbService: &createKnowledgeFileKBServiceStub{kb: &types.KnowledgeBase{ID: "kb-1"}},
		fileSvc:   fileSvc,
		task:      task,
	}

	chunkSize := 512
	overrides := &types.KnowledgeProcessOverrides{
		ChunkingConfig: &types.ChunkingConfigOverride{ChunkingConfig: types.ChunkingConfig{ChunkSize: chunkSize}},
		SummaryEnabled: processConfigBoolPtr(false),
	}

	knowledge, err := svc.CreateKnowledgeFromFile(
		newCreateKnowledgeFileContext(),
		"kb-1",
		newMultipartFileHeader(t, "doc.txt", "hello"),
		map[string]string{"source": "test"},
		nil,
		"",
		nil,
		"",
		overrides,
	)

	require.NoError(t, err)
	require.NotNil(t, knowledge)
	require.Equal(t, 1, repo.createCalls)
	require.NotNil(t, repo.createdKnowledge)

	parsed, err := repo.createdKnowledge.ProcessOverrides()
	require.NoError(t, err)
	require.NotNil(t, parsed)
	require.NotNil(t, parsed.SummaryEnabled)
	require.False(t, *parsed.SummaryEnabled)
	require.NotNil(t, parsed.ChunkingConfig)
	require.Equal(t, chunkSize, parsed.ChunkingConfig.ChunkSize)

	metadataMap, err := repo.createdKnowledge.Metadata.Map()
	require.NoError(t, err)
	require.Equal(t, "test", metadataMap["source"])
}

func newCreateKnowledgeFileContext() context.Context {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{})
	return ctx
}

func newMultipartFileHeader(t *testing.T, filename string, content string) *multipart.FileHeader {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write([]byte(content))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest("POST", "/", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	require.NoError(t, req.ParseMultipartForm(1024))
	return req.MultipartForm.File["file"][0]
}

type createDocumentTenantRepo struct {
	interfaces.TenantRepository
	tenant         *types.Tenant
	lookedUp       []uint64
	adjustedTenant uint64
	storageDelta   int64
}

func (r *createDocumentTenantRepo) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	r.lookedUp = append(r.lookedUp, id)
	return r.tenant, nil
}

func (r *createDocumentTenantRepo) AdjustStorageUsed(_ context.Context, id uint64, delta int64) error {
	r.adjustedTenant = id
	r.storageDelta = delta
	return nil
}

type createDocumentMemberPolicy struct{}

func (createDocumentMemberPolicy) CheckMemberKB(
	context.Context, string, types.Caller,
) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleEditor, true, nil
}

func (createDocumentMemberPolicy) CheckTenantKBPermission(
	context.Context, string, uint64, types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return "", false, nil
}

func TestSharedDocumentCreationUsesKBWorkspace(t *testing.T) {
	t.Setenv("SSRF_WHITELIST", "documents.example")
	utils.ResetSSRFWhitelistForTest()
	t.Cleanup(utils.ResetSSRFWhitelistForTest)

	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 7, MemberSharingEnabled: true}
	caller := types.Caller{TenantID: 1, UserID: "member", Role: types.TenantRoleContributor}
	ctx := types.WithExecutionTenant(types.WithCaller(context.Background(), caller), caller.TenantID)
	callerTenant := &types.Tenant{ID: caller.TenantID, StorageQuota: 1, StorageUsed: 1}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, callerTenant)
	grant, err := access.ResolveKB(ctx, access.KBRequest{Caller: caller}, kb, types.OrgRoleEditor, createDocumentMemberPolicy{}, nil)
	require.NoError(t, err)
	writeCtx := grant.Context(ctx)

	cases := []struct {
		name   string
		create func(*testing.T, *knowledgeService) (*types.Knowledge, error)
	}{
		{"file", func(t *testing.T, svc *knowledgeService) (*types.Knowledge, error) {
			file := newMultipartFileHeader(t, "doc.txt", "hello")
			return svc.CreateKnowledgeFromFile(writeCtx, kb.ID, file, nil, nil, "", nil, "", nil)
		}},
		{"web link", func(_ *testing.T, svc *knowledgeService) (*types.Knowledge, error) {
			return svc.CreateKnowledgeFromURL(writeCtx, kb.ID, "https://documents.example/article", "", "", nil, "", nil, "", nil)
		}},
		{"file link", func(_ *testing.T, svc *knowledgeService) (*types.Knowledge, error) {
			return svc.CreateKnowledgeFromURL(writeCtx, kb.ID, "https://documents.example/doc.txt", "", "", nil, "", nil, "", nil)
		}},
		{"note", func(_ *testing.T, svc *knowledgeService) (*types.Knowledge, error) {
			return svc.CreateKnowledgeFromManual(writeCtx, kb.ID, &types.ManualKnowledgePayload{
				Title: "Note", Content: "hello", Status: types.ManualKnowledgeStatusPublish,
			}, "")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &createKnowledgeFileRepoStub{}
			task := &createKnowledgeTaskEnqueuerStub{}
			tenants := &createDocumentTenantRepo{tenant: &types.Tenant{ID: kb.TenantID}}
			svc := &knowledgeService{
				repo: repo, task: task, tenantRepo: tenants,
				kbService: &createKnowledgeFileKBServiceStub{kb: kb},
				fileSvc:   &createKnowledgeFileServiceStub{},
			}
			doc, err := tc.create(t, svc)
			require.NoError(t, err)
			require.Equal(t, kb.TenantID, doc.TenantID)
			require.Equal(t, kb.ID, doc.KnowledgeBaseID)
			require.Equal(t, 1, task.calls)
			require.Equal(t, []uint64{kb.TenantID}, tenants.lookedUp)
			require.Equal(t, caller, types.CallerFromContext(repo.writeCtx))
			require.NoError(t, access.RequireKBWrite(repo.writeCtx, kb))
			tenant, ok := types.TenantInfoFromContext(repo.writeCtx)
			require.True(t, ok)
			require.Equal(t, kb.TenantID, tenant.ID)
		})
	}

	t.Run("reparse queues work in the KB workspace", func(t *testing.T) {
		h := newReparseHarness(t, types.ParseStatusCompleted)
		tenants := &createDocumentTenantRepo{tenant: &types.Tenant{ID: kb.TenantID, StorageUsed: 10}}
		h.svc.tenantRepo = tenants
		h.repo.row.StorageSize = 5

		_, err := h.svc.WithDocumentWriteTenantInfo(types.WithExecutionTenant(ctx, kb.TenantID), kb)
		require.Error(t, err)
		require.Empty(t, tenants.lookedUp)

		reparseCtx, err := h.svc.WithDocumentWriteTenantInfo(writeCtx, kb)
		require.NoError(t, err)
		require.Equal(t, caller, types.CallerFromContext(reparseCtx))
		doc, err := h.svc.ReparseKnowledge(reparseCtx, h.original.ID, nil)
		require.NoError(t, err)
		require.Equal(t, types.ParseStatusPending, doc.ParseStatus)
		require.Zero(t, tenants.adjustedTenant)
		require.Zero(t, tenants.storageDelta)
		require.EqualValues(t, 5, h.repo.row.StorageSize)
		require.EqualValues(t, 1, callerTenant.StorageUsed)
		require.Len(t, h.tasks.payloads, 1)
		require.Equal(t, kb.TenantID, h.tasks.payloads[0].TenantID)
	})
}
