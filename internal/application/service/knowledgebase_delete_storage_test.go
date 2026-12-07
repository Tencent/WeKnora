package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"os"
	"sync"
	"testing"

	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type multiBackendResolverStub struct {
	backends   map[string]interfaces.FileService
	providers  map[string]string
	resolveErr map[string]error
	calls      []string
}

func (r *multiBackendResolverStub) ResolveBackend(
	_ context.Context, tenant *types.Tenant, backendID, provider string,
) (*types.StorageBackend, error) {
	if err := r.resolveErr[backendID]; err != nil {
		return nil, err
	}
	p := r.providers[backendID]
	if p == "" {
		p = provider
	}
	return &types.StorageBackend{
		ID:       backendID,
		TenantID: tenant.ID,
		Provider: p,
		Status:   types.StorageBackendStatusActive,
	}, nil
}

func (r *multiBackendResolverStub) ResolveFileService(
	_ context.Context, tenant *types.Tenant, backendID, provider, _ string,
) (interfaces.FileService, string, error) {
	r.calls = append(r.calls, fmt.Sprintf("%d|%s|%s", tenant.ID, backendID, provider))
	if err := r.resolveErr[backendID]; err != nil {
		return nil, "", err
	}
	if svc, ok := r.backends[backendID]; ok {
		p := r.providers[backendID]
		if p == "" {
			p = provider
		}
		return svc, p, nil
	}
	return nil, "", fmt.Errorf("storage backend %q not registered", backendID)
}

type failingDeleteWrapper struct {
	interfaces.FileService
	mu        sync.Mutex
	failPaths map[string]error
	deleted   []string
}

func (w *failingDeleteWrapper) DeleteFile(ctx context.Context, filePath string) error {
	w.mu.Lock()
	err := w.failPaths[filePath]
	w.mu.Unlock()
	if err != nil {
		return err
	}
	if delErr := w.FileService.DeleteFile(ctx, filePath); delErr != nil {
		return delErr
	}
	w.mu.Lock()
	w.deleted = append(w.deleted, filePath)
	w.mu.Unlock()
	return nil
}

type panicOnDeleteFileService struct{}

func (panicOnDeleteFileService) CheckConnectivity(context.Context) error { return nil }

func (panicOnDeleteFileService) SaveFile(context.Context, *multipart.FileHeader, uint64, string) (string, error) {
	return "", nil
}

func (panicOnDeleteFileService) SaveBytes(context.Context, []byte, uint64, string, bool) (string, error) {
	return "", nil
}

func (panicOnDeleteFileService) GetFile(context.Context, string) (io.ReadCloser, error) {
	return nil, os.ErrNotExist
}

func (panicOnDeleteFileService) GetFileURL(context.Context, string) (string, error) { return "", nil }

func (panicOnDeleteFileService) DeleteFile(_ context.Context, p string) error {
	return fmt.Errorf("unexpected global DeleteFile(%q)", p)
}

func (panicOnDeleteFileService) CopyFile(context.Context, string, uint64, string) (string, error) {
	return "", nil
}

type kbDeleteTenantRepoStub struct {
	interfaces.TenantRepository
	tenants     map[uint64]*types.Tenant
	adjustCalls []int64
	getErrByID  map[uint64]error
}

func (r *kbDeleteTenantRepoStub) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	if err := r.getErrByID[id]; err != nil {
		return nil, err
	}
	return r.tenants[id], nil
}

// record mirrors what the repository reports as charged, so a test can assert the
// delta without the service layer performing the write itself.
func (r *kbDeleteTenantRepoStub) record(delta int64) {
	r.adjustCalls = append(r.adjustCalls, delta)
}

func (r *kbDeleteTenantRepoStub) AdjustStorageUsed(_ context.Context, _ uint64, delta int64) error {
	r.adjustCalls = append(r.adjustCalls, delta)
	return nil
}

type kbDeleteStatefulChunkRepo struct {
	interfaces.ChunkRepository
	imageInfos  []interfaces.ChunkImageInfo
	deleteCalls int
}

func (r *kbDeleteStatefulChunkRepo) ListImageInfoByKnowledgeIDs(
	context.Context, uint64, []string,
) ([]interfaces.ChunkImageInfo, error) {
	return r.imageInfos, nil
}

func (r *kbDeleteStatefulChunkRepo) DeleteChunksByKnowledgeID(context.Context, uint64, string) error {
	r.deleteCalls++
	return nil
}

type kbDeletePayloadEnqueuer struct {
	interfaces.TaskEnqueuer
	tasks []*asynq.Task
}

func (e *kbDeletePayloadEnqueuer) Enqueue(task *asynq.Task, _ ...asynq.Option) (*asynq.TaskInfo, error) {
	e.tasks = append(e.tasks, task)
	return &asynq.TaskInfo{ID: "task-kb-del"}, nil
}

type kbDeleteSingleKBRepo struct {
	interfaces.KnowledgeBaseRepository
	kb      *types.KnowledgeBase
	deleted []string
}

func (r *kbDeleteSingleKBRepo) GetKnowledgeBaseByID(context.Context, string) (*types.KnowledgeBase, error) {
	return r.kb, nil
}

func (r *kbDeleteSingleKBRepo) DeleteKnowledgeBase(_ context.Context, id string) error {
	r.deleted = append(r.deleted, id)
	return nil
}

func TestDeleteKnowledgeBaseSnapshotsStorageBindingIntoPayload(t *testing.T) {
	backendID := "backend-s3-dedicated"
	kb := &types.KnowledgeBase{
		ID:                    "kb-s3",
		TenantID:              7,
		Name:                  "S3 KB",
		StorageBackendID:      &backendID,
		StorageProviderConfig: &types.StorageProviderConfig{Provider: "s3"},
	}
	enqueuer := &kbDeletePayloadEnqueuer{}
	svc := &knowledgeBaseService{
		repo:        &kbDeleteSingleKBRepo{kb: kb},
		asynqClient: enqueuer,
	}

	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(7))
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 7})
	require.NoError(t, svc.DeleteKnowledgeBase(ctx, kb.ID))
	require.Len(t, enqueuer.tasks, 1)

	var payload types.KBDeletePayload
	require.NoError(t, json.Unmarshal(enqueuer.tasks[0].Payload(), &payload))
	require.NotNil(t, payload.StorageBackendID)
	assert.Equal(t, backendID, *payload.StorageBackendID)
	assert.Equal(t, "s3", payload.StorageProvider)
}

func TestProcessKBDeleteUsesBoundStorageBackendAndPerResourceBackend(t *testing.T) {
	const (
		tenantID = uint64(7)
		kbID     = "kb-bound-a"
		backendA = "backend-a"
		backendB = "backend-b"
	)
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)

	localA := filesvc.NewLocalFileService(t.TempDir(), "")
	scopedA := filesvc.NewBackendScopedFileService(backendA, localA)
	svcA := filesvc.NewResourceCatalogFileService(scopedA, catalog)

	localB := filesvc.NewLocalFileService(t.TempDir(), "")
	scopedB := filesvc.NewBackendScopedFileService(backendB, localB)
	svcB := filesvc.NewResourceCatalogFileService(scopedB, catalog)

	// 1. Source document file stored on KB's bound backend A (via catalog).
	sourceRef, err := svcA.SaveBytes(ctx, []byte("pdf-bytes-中文"), tenantID, "doc.pdf", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		ctx, sourceRef, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationSourceFile,
	))

	// 2. Extracted image stored on KB's bound backend A.
	imgARef, err := svcA.SaveBytes(ctx, []byte("\x89PNG\r\n\x1a\nimg-a"), tenantID, "a.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		ctx, imgARef, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationExtractedImage,
	))

	// 3. Markdown-only attachment stored on backend B (exclusively owned by kn-1).
	imgBOnlyRef, err := svcB.SaveBytes(ctx, []byte("\x89PNG\r\n\x1a\nimg-b-only"), tenantID, "b1.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		ctx, imgBOnlyRef, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationAttachment,
	))

	// 4. Shared resource on backend B ALSO claimed by another KB's document — must survive!
	imgBSharedRef, err := svcB.SaveBytes(ctx, []byte("\x89PNG\r\n\x1a\nimg-b-shared"), tenantID, "b2.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		ctx, imgBSharedRef, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationAttachment,
	))
	require.NoError(t, catalog.Bind(
		ctx, imgBSharedRef, types.ResourceOwnerKnowledge, "other-kn", types.ResourceRelationAttachment,
	))

	// 5. Legacy backend-scoped path without catalog handle on backend A.
	legacyPath, err := scopedA.SaveBytes(ctx, []byte("legacy-doc"), tenantID, "legacy.txt", false)
	require.NoError(t, err)

	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{backendA: svcA, backendB: svcB},
		providers: map[string]string{backendA: "local", backendB: "local"},
	}
	tenantRepo := &kbDeleteTenantRepoStub{
		tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}},
	}
	kgRepo := &kbDeleteTrackingKnowledgeRepo{
		populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
			items: []*types.Knowledge{
				{ID: "kn-1", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: sourceRef, StorageSize: 100},
				{ID: "kn-2", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: legacyPath, StorageSize: 50},
			},
			charge: tenantRepo.record,
		},
	}
	chunkRepo := &kbDeleteStatefulChunkRepo{
		imageInfos: []interfaces.ChunkImageInfo{
			{KnowledgeID: "kn-1", ImageInfo: mustImageInfoJSON(t, []types.ImageInfo{{URL: imgARef}})},
		},
	}

	svc := &knowledgeBaseService{
		kgRepo:          kgRepo,
		chunkRepo:       chunkRepo,
		modelService:    kbCleanupModelService{},
		tenantRepo:      tenantRepo,
		fileSvc:         panicOnDeleteFileService{}, // global default MUST NOT be touched
		storageResolver: resolver,
		resourceCatalog: catalog,
	}

	backendPtr := backendA
	rawPayload, err := json.Marshal(types.KBDeletePayload{
		TenantID:         tenantID,
		KnowledgeBaseID:  kbID,
		StorageBackendID: &backendPtr,
		StorageProvider:  "local",
	})
	require.NoError(t, err)

	require.NoError(t, svc.ProcessKBDelete(ctx, asynq.NewTask(types.TypeKBDelete, rawPayload)))

	// Exclusive objects on both backend A and backend B must be physically deleted.
	_, err = svcA.GetFile(ctx, sourceRef)
	assert.Error(t, err, "source file on backend A must be removed")
	_, err = svcA.GetFile(ctx, imgARef)
	assert.Error(t, err, "extracted image on backend A must be removed")
	_, err = scopedA.GetFile(ctx, legacyPath)
	assert.Error(t, err, "legacy backend-scoped file on backend A must be removed")
	_, err = svcB.GetFile(ctx, imgBOnlyRef)
	assert.Error(t, err, "exclusive resource on backend B must be removed")

	// Shared object claimed by another KB must remain readable.
	rc, err := svcB.GetFile(ctx, imgBSharedRef)
	require.NoError(t, err, "shared resource still claimed by other-kn must survive")
	_ = rc.Close()

	assert.Equal(t, 1, kgRepo.deleteCalls)
	assert.Equal(t, 2, chunkRepo.deleteCalls)
	assert.Equal(t, []int64{-150}, tenantRepo.adjustCalls)
}

func TestProcessKBDeleteRetriesOnStorageErrorWithoutLeakingOrDoubleQuota(t *testing.T) {
	const (
		tenantID = uint64(9)
		kbID     = "kb-retry"
		backendA = "backend-retry"
	)
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)

	localA := filesvc.NewLocalFileService(t.TempDir(), "")
	scopedA := filesvc.NewBackendScopedFileService(backendA, localA)
	baseSvcA := filesvc.NewResourceCatalogFileService(scopedA, catalog)

	file1, err := baseSvcA.SaveBytes(ctx, []byte("file-1"), tenantID, "f1.pdf", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(ctx, file1, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationSourceFile))

	file2, err := baseSvcA.SaveBytes(ctx, []byte("file-2"), tenantID, "f2.pdf", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(ctx, file2, types.ResourceOwnerKnowledge, "kn-2", types.ResourceRelationSourceFile))

	mdImg, err := baseSvcA.SaveBytes(ctx, []byte("\x89PNG\r\n\x1a\nmd-only"), tenantID, "md.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(ctx, mdImg, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationAttachment))

	transientErr := errors.New("s3 503 service unavailable")
	flakySvcA := &failingDeleteWrapper{
		FileService: baseSvcA,
		failPaths: map[string]error{
			file2: transientErr,
			mdImg: transientErr,
		},
	}

	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{backendA: flakySvcA},
		providers: map[string]string{backendA: "local"},
	}
	tenantRepo := &kbDeleteTenantRepoStub{
		tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}},
	}
	kgRepo := &kbDeleteTrackingKnowledgeRepo{
		populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
			items: []*types.Knowledge{
				{ID: "kn-1", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: file1, StorageSize: 200},
				{ID: "kn-2", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: file2, StorageSize: 300},
			},
			charge: tenantRepo.record,
		},
	}
	chunkRepo := &kbDeleteStatefulChunkRepo{}

	svc := &knowledgeBaseService{
		kgRepo:          kgRepo,
		chunkRepo:       chunkRepo,
		modelService:    kbCleanupModelService{},
		tenantRepo:      tenantRepo,
		fileSvc:         panicOnDeleteFileService{},
		storageResolver: resolver,
		resourceCatalog: catalog,
	}

	backendPtr := backendA
	rawPayload, err := json.Marshal(types.KBDeletePayload{
		TenantID:         tenantID,
		KnowledgeBaseID:  kbID,
		StorageBackendID: &backendPtr,
		StorageProvider:  "local",
	})
	require.NoError(t, err)
	task := asynq.NewTask(types.TypeKBDelete, rawPayload)

	// Attempt 1: file2 and mdImg fail transiently -> task must fail for retry,
	// leaving DB rows, chunks, and tenant StorageUsed untouched.
	err = svc.ProcessKBDelete(ctx, task)
	require.ErrorIs(t, err, transientErr)
	assert.Equal(t, 0, kgRepo.deleteCalls, "knowledge rows must survive until storage cleanup succeeds")
	assert.Equal(t, 0, chunkRepo.deleteCalls, "chunks must survive until storage cleanup succeeds")
	assert.Empty(t, tenantRepo.adjustCalls, "tenant storage quota must not be decremented on failed attempt")

	// file1 was already deleted on attempt 1; mdImg binding must have been
	// restored so attempt 2 still rediscovers it via ListReferencesByOwner.
	_, err = baseSvcA.GetFile(ctx, file1)
	assert.Error(t, err)
	refs, err := catalog.ListReferencesByOwner(ctx, types.ResourceOwnerKnowledge, "kn-1")
	require.NoError(t, err)
	assert.Contains(t, refs, mdImg)

	// Attempt 2: storage recovers -> file1 skipped idempotently, file2 & mdImg
	// deleted cleanly, DB rows removed, and StorageUsed decremented exactly once.
	flakySvcA.mu.Lock()
	flakySvcA.failPaths = map[string]error{}
	flakySvcA.mu.Unlock()

	require.NoError(t, svc.ProcessKBDelete(ctx, task))
	_, err = baseSvcA.GetFile(ctx, file2)
	assert.Error(t, err, "file2 must be deleted on retry")
	_, err = baseSvcA.GetFile(ctx, mdImg)
	assert.Error(t, err, "markdown-only attachment must be deleted on retry")
	assert.Equal(t, 1, kgRepo.deleteCalls)
	assert.Equal(t, 2, chunkRepo.deleteCalls)
	assert.Equal(t, []int64{-500}, tenantRepo.adjustCalls)
}

// TestProcessKBDeleteChargesOnlyTheRowsItRemoved pins the knowledge-base side of
// the storage arbitration at the service boundary: the delete hands the whole live
// set to the charging repository call and charges nothing itself, so only the rows
// the repository reports as removed reach the tenant.
//
// The arbitration itself (which rows count as removed, and that the charge and the
// soft delete commit together) is pinned in the repository test
// TestDeleteKnowledgeListReportingAndChargeStorageChargesOnlyOwnedRows and
// ...RollsBackWhenChargeFails: it lives inside the transaction now, where a
// service-level stub cannot observe it.
func TestProcessKBDeleteChargesOnlyTheRowsItRemoved(t *testing.T) {
	const (
		tenantID = uint64(21)
		kbID     = "kb-partial"
	)
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)
	tenantRepo := &kbDeleteTenantRepoStub{
		tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}},
	}
	kgRepo := &kbDeletePartialKnowledgeRepo{
		kbDeleteTrackingKnowledgeRepo: kbDeleteTrackingKnowledgeRepo{
			populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{items: []*types.Knowledge{
				{ID: "kn-own", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", StorageSize: 200},
				{ID: "kn-taken", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", StorageSize: 300},
			}, charge: tenantRepo.record},
		},
		// The concurrent delete already took kn-taken.
		owned: []string{"kn-own"},
	}
	svc := &knowledgeBaseService{
		kgRepo:          kgRepo,
		chunkRepo:       &kbDeleteStatefulChunkRepo{},
		modelService:    kbCleanupModelService{},
		tenantRepo:      tenantRepo,
		fileSvc:         panicOnDeleteFileService{},
		resourceCatalog: catalog,
	}

	rawPayload, err := json.Marshal(types.KBDeletePayload{TenantID: tenantID, KnowledgeBaseID: kbID})
	require.NoError(t, err)

	require.NoError(t, svc.ProcessKBDelete(ctx, asynq.NewTask(types.TypeKBDelete, rawPayload)))
	assert.Equal(t, 1, kgRepo.deleteCalls)
	assert.Equal(t, []int64{-200}, tenantRepo.adjustCalls,
		"only the row this attempt removed may be deducted from tenant storage")
}

func TestProcessKBDeleteFailsRetryablyWhenBoundBackendUnavailable(t *testing.T) {
	const (
		tenantID = uint64(11)
		kbID     = "kb-down"
		backendA = "backend-down"
	)
	backendErr := errors.New("storage backend is not active")
	resolver := &multiBackendResolverStub{
		resolveErr: map[string]error{backendA: backendErr},
	}
	tenantRepo := &kbDeleteTenantRepoStub{
		tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}},
	}
	kgRepo := &kbDeleteTrackingKnowledgeRepo{
		populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
			items: []*types.Knowledge{
				{ID: "kn-1", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: "s3://bucket/11/kn-1/a.pdf"},
			},
		},
	}
	svc := &knowledgeBaseService{
		kgRepo:          kgRepo,
		chunkRepo:       &kbDeleteStatefulChunkRepo{},
		modelService:    kbCleanupModelService{},
		tenantRepo:      tenantRepo,
		fileSvc:         panicOnDeleteFileService{},
		storageResolver: resolver,
	}

	backendPtr := backendA
	rawPayload, err := json.Marshal(types.KBDeletePayload{
		TenantID:         tenantID,
		KnowledgeBaseID:  kbID,
		StorageBackendID: &backendPtr,
		StorageProvider:  "s3",
	})
	require.NoError(t, err)

	err = svc.ProcessKBDelete(context.Background(), asynq.NewTask(types.TypeKBDelete, rawPayload))
	require.ErrorIs(t, err, backendErr)
	assert.Equal(t, 0, kgRepo.deleteCalls, "must not fall back to global fileSvc or delete DB rows")
}

func TestProcessKBDeletePreservesSharedSourceFile(t *testing.T) {
	const (
		tenantID = uint64(12)
		kbID     = "kb-shared-src"
		backendA = "backend-shared"
	)
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)
	localA := filesvc.NewLocalFileService(t.TempDir(), "")
	svcA := filesvc.NewResourceCatalogFileService(filesvc.NewBackendScopedFileService(backendA, localA), catalog)

	sharedSource, err := svcA.SaveBytes(ctx, []byte("\x89PNG\r\n\x1a\nshared-src"), tenantID, "photo.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		ctx, sharedSource, types.ResourceOwnerKnowledge, "kn-1", types.ResourceRelationSourceFile,
	))
	require.NoError(t, catalog.Bind(
		ctx, sharedSource, types.ResourceOwnerKnowledge, "other-kn", types.ResourceRelationSourceFile,
	))

	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{backendA: svcA},
		providers: map[string]string{backendA: "local"},
	}
	svc := &knowledgeBaseService{
		kgRepo: &kbDeleteTrackingKnowledgeRepo{
			populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
				items: []*types.Knowledge{
					{ID: "kn-1", KnowledgeBaseID: kbID, EmbeddingModelID: "m1", FilePath: sharedSource},
				},
			},
		},
		chunkRepo:       &kbDeleteStatefulChunkRepo{},
		modelService:    kbCleanupModelService{},
		tenantRepo:      &kbDeleteTenantRepoStub{tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}}},
		fileSvc:         panicOnDeleteFileService{},
		storageResolver: resolver,
		resourceCatalog: catalog,
	}

	backendPtr := backendA
	rawPayload, err := json.Marshal(types.KBDeletePayload{
		TenantID:         tenantID,
		KnowledgeBaseID:  kbID,
		StorageBackendID: &backendPtr,
		StorageProvider:  "local",
	})
	require.NoError(t, err)
	require.NoError(t, svc.ProcessKBDelete(ctx, asynq.NewTask(types.TypeKBDelete, rawPayload)))

	rc, err := svcA.GetFile(ctx, sharedSource)
	require.NoError(t, err, "source file still claimed by other-kn must remain readable")
	_ = rc.Close()
}

func TestProcessKBDeleteSkipsExternalHTTPImageURLs(t *testing.T) {
	const (
		tenantID = uint64(13)
		kbID     = "kb-ext-img"
		backendA = "backend-cloud"
	)
	strictCloud := &failingDeleteWrapper{
		FileService: panicOnDeleteFileService{},
		failPaths: map[string]error{
			"https://cdn.example.com/chart.png": errors.New("invalid s3 file path"),
		},
	}
	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{backendA: strictCloud},
		providers: map[string]string{backendA: "s3"},
	}
	kgRepo := &kbDeleteTrackingKnowledgeRepo{
		populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
			items: []*types.Knowledge{{ID: "kn-1", KnowledgeBaseID: kbID, EmbeddingModelID: "m1"}},
		},
	}
	chunkRepo := &kbDeleteStatefulChunkRepo{
		imageInfos: []interfaces.ChunkImageInfo{
			{
				KnowledgeID: "kn-1",
				ImageInfo: mustImageInfoJSON(t, []types.ImageInfo{
					{URL: "https://cdn.example.com/chart.png"},
				}),
			},
		},
	}
	svc := &knowledgeBaseService{
		kgRepo:          kgRepo,
		chunkRepo:       chunkRepo,
		modelService:    kbCleanupModelService{},
		tenantRepo:      &kbDeleteTenantRepoStub{tenants: map[uint64]*types.Tenant{tenantID: {ID: tenantID}}},
		storageResolver: resolver,
	}
	backendPtr := backendA
	rawPayload, err := json.Marshal(types.KBDeletePayload{
		TenantID:         tenantID,
		KnowledgeBaseID:  kbID,
		StorageBackendID: &backendPtr,
		StorageProvider:  "s3",
	})
	require.NoError(t, err)
	require.NoError(t, svc.ProcessKBDelete(context.Background(), asynq.NewTask(types.TypeKBDelete, rawPayload)))
	assert.Equal(t, 1, kgRepo.deleteCalls)
}

func TestProcessKBDeleteRetriesWhenImageDiscoveryFails(t *testing.T) {
	listErr := errors.New("db connection reset")
	chunkRepo := &kbDeleteFailingChunkRepo{listErr: listErr}
	kgRepo := &kbDeleteTrackingKnowledgeRepo{
		populatedKBKnowledgeRepo: populatedKBKnowledgeRepo{
			items: []*types.Knowledge{{ID: "kn-1", KnowledgeBaseID: "kb-img-err", EmbeddingModelID: "m1"}},
		},
	}
	svc := &knowledgeBaseService{
		kgRepo:       kgRepo,
		chunkRepo:    chunkRepo,
		modelService: kbCleanupModelService{},
	}
	err := svc.ProcessKBDelete(context.Background(), kbDeletePayload(t, "kb-img-err", 1))
	require.ErrorIs(t, err, listErr)
	assert.Equal(t, 0, kgRepo.deleteCalls, "must not delete knowledge rows when image discovery failed")
}

type kbDeleteFailingChunkRepo struct {
	interfaces.ChunkRepository
	listErr error
}

func (r *kbDeleteFailingChunkRepo) ListImageInfoByKnowledgeIDs(
	context.Context, uint64, []string,
) ([]interfaces.ChunkImageInfo, error) {
	return nil, r.listErr
}

func TestDeleteKnowledgePreservesSharedSourceFile(t *testing.T) {
	f := newDocumentWriteFixture(t)
	catalog, _ := newResourceCatalogForTest(t)
	physical := filesvc.NewLocalFileService(t.TempDir(), "")
	f.svc.resourceCatalog = catalog
	f.svc.fileSvc = filesvc.NewResourceCatalogFileService(physical, catalog)

	sharedSource, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("\x89PNG\r\n\x1a\nshared-doc"), 7, "doc.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		f.ctx, sharedSource, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationSourceFile,
	))
	require.NoError(t, catalog.Bind(
		f.ctx, sharedSource, types.ResourceOwnerKnowledge, "other-doc", types.ResourceRelationSourceFile,
	))
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("file_path", sharedSource).Error)

	require.NoError(t, f.svc.DeleteKnowledge(f.ctx, "doc"))
	rc, err := f.svc.fileSvc.GetFile(f.ctx, sharedSource)
	require.NoError(t, err, "shared source file still claimed by other-doc must survive DeleteKnowledge")
	_ = rc.Close()
}
