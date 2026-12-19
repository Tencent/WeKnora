package service

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

// stubStorageResolver records resolution requests and returns a fixed
// FileService, so tests can observe which storage instance chat-attachment
// operations target without a live storage backend.
type stubStorageResolver struct {
	svc      interfaces.FileService
	provider string
	err      error

	lastBackendID string
	lastProvider  string
}

func (r *stubStorageResolver) ResolveFileService(
	_ context.Context, _ *types.Tenant, backendID, provider, _ string,
) (interfaces.FileService, string, error) {
	r.lastBackendID, r.lastProvider = backendID, provider
	if r.err != nil {
		return nil, "", r.err
	}
	return r.svc, r.provider, nil
}

func (r *stubStorageResolver) ResolveBackend(
	context.Context, *types.Tenant, string, string,
) (*types.StorageBackend, error) {
	return nil, nil
}

func newWorkspaceBackendStack(
	t *testing.T,
) (interfaces.ResourceCatalog, interfaces.FileService, interfaces.FileService) {
	t.Helper()
	catalog, _ := newResourceCatalogForTest(t)
	globalFS := files.NewResourceCatalogFileService(files.NewLocalFileService(t.TempDir(), ""), catalog)
	workspaceFS := files.NewResourceCatalogFileService(
		files.NewBackendScopedFileService("backend-1", files.NewLocalFileService(t.TempDir(), "")), catalog,
	)
	return catalog, globalFS, workspaceFS
}

func TestTemporaryDocumentCreateRoutesBytesToWorkspaceBackend(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, workspaceFS := newWorkspaceBackendStack(t)
	resolver := &stubStorageResolver{svc: workspaceFS, provider: "minio"}
	svc := &temporaryDocumentService{
		repo:            &attachmentLifecycleRepo{docs: map[string]*types.TemporaryDocument{}},
		fileService:     globalFS,
		storageResolver: resolver,
		resourceCatalog: catalog,
		taskEnqueuer:    &createKnowledgeTaskEnqueuerStub{},
	}
	document, err := svc.Create(ctx, 7, "session", "upload.txt", "text/plain", int64(len("hello")),
		strings.NewReader("hello"), types.TemporaryDocumentCreateOptions{})
	require.NoError(t, err)
	require.Empty(t, resolver.lastBackendID,
		"default writes resolve the workspace default backend, not an explicit one")
	file, err := workspaceFS.GetFile(ctx, document.ResourceRef)
	require.NoError(t, err, "attachment bytes must live on the workspace backend")
	_ = file.Close()
	_, err = globalFS.GetFile(ctx, document.ResourceRef)
	require.Error(t, err, "attachment bytes must not land on the process-global backend")
}

func TestTemporaryDocumentCreateFallsBackWhenResolutionFails(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, workspaceFS := newWorkspaceBackendStack(t)
	svc := &temporaryDocumentService{
		repo:            &attachmentLifecycleRepo{docs: map[string]*types.TemporaryDocument{}},
		fileService:     globalFS,
		storageResolver: &stubStorageResolver{err: errors.New("workspace backend unreachable")},
		resourceCatalog: catalog,
		taskEnqueuer:    &createKnowledgeTaskEnqueuerStub{},
	}
	document, err := svc.Create(ctx, 7, "session", "upload.txt", "text/plain", int64(len("hello")),
		strings.NewReader("hello"), types.TemporaryDocumentCreateOptions{})
	require.NoError(t, err, "a broken workspace backend degrades to the global backend instead of dropping the upload")
	file, err := globalFS.GetFile(ctx, document.ResourceRef)
	require.NoError(t, err)
	_ = file.Close()
	_, err = workspaceFS.GetFile(ctx, document.ResourceRef)
	require.Error(t, err)
}

func TestTemporaryDocumentOpenFileResolvesWorkspaceBackendResource(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, workspaceFS := newWorkspaceBackendStack(t)
	payload := []byte("identical image content")
	ref, err := workspaceFS.SaveBytes(ctx, payload, 7, "chart.png", false)
	require.NoError(t, err)
	// A legacy upload stored this workspace-scoped handle as the attachment's
	// ResourceRef (pre-dedup-guard content sharing); the global local driver
	// can no longer serve it.
	repo := &attachmentLifecycleRepo{docs: map[string]*types.TemporaryDocument{
		"doc-1": {
			ID: "doc-1", TenantID: 7, SessionID: "session", ResourceRef: ref,
			FileName: "chart.png", FileType: ".png",
		},
	}}
	svc := &temporaryDocumentService{
		repo:            repo,
		fileService:     globalFS,
		storageResolver: &stubStorageResolver{svc: workspaceFS, provider: "minio"},
		resourceCatalog: catalog,
	}
	_, err = globalFS.GetFile(ctx, ref)
	require.Error(t, err, "precondition: the global backend cannot serve a workspace-scoped reference")
	file, name, err := svc.OpenFile(ctx, 7, "session", "doc-1")
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	require.Equal(t, "chart.png", name)
	data, err := io.ReadAll(file)
	require.NoError(t, err)
	require.Equal(t, payload, data)
}

func TestTemporaryDocumentParseReadsWorkspaceBackendResource(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, workspaceFS := newWorkspaceBackendStack(t)
	payload := []byte("plain attachment text")
	ref, err := workspaceFS.SaveBytes(ctx, payload, 7, "notes.txt", false)
	require.NoError(t, err)
	svc := &temporaryDocumentService{
		fileService:     globalFS,
		storageResolver: &stubStorageResolver{svc: workspaceFS, provider: "minio"},
		resourceCatalog: catalog,
	}
	content, _, _, err := svc.parse(ctx, &types.TemporaryDocument{
		ID: "doc-1", TenantID: 7, FileName: "notes.txt", FileType: ".txt", ResourceRef: ref,
	})
	require.NoError(t, err)
	require.Equal(t, string(payload), content)
}

func TestTemporaryDocumentRejectsCrossTenantResource(t *testing.T) {
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)
	foreignFS := files.NewResourceCatalogFileService(
		files.NewBackendScopedFileService("backend-1", files.NewLocalFileService(t.TempDir(), "")), catalog,
	)
	ref, err := foreignFS.SaveBytes(ctx, []byte("image"), 8, "foreign.png", false)
	require.NoError(t, err)
	svc := &temporaryDocumentService{
		fileService:     foreignFS,
		storageResolver: &stubStorageResolver{svc: foreignFS, provider: "local"},
		resourceCatalog: catalog,
	}
	resolved := svc.resolveFileServiceForRef(ctx, 7, ref)
	_, err = resolved.GetFile(ctx, ref)
	require.Error(t, err)
	require.Contains(t, err.Error(), "another tenant")
}

func TestTemporaryDocumentRefResolutionFailsLoudlyWithoutBackend(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, workspaceFS := newWorkspaceBackendStack(t)
	ref, err := workspaceFS.SaveBytes(ctx, []byte("image"), 7, "chart.png", false)
	require.NoError(t, err)
	svc := &temporaryDocumentService{
		fileService:     globalFS,
		storageResolver: &stubStorageResolver{err: errors.New("workspace backend unreachable")},
		resourceCatalog: catalog,
	}
	resolved := svc.resolveFileServiceForRef(ctx, 7, ref)
	_, err = resolved.GetFile(ctx, ref)
	require.Error(t, err, "an unresolvable explicit backend must surface, not fall back to the global driver")
	require.Contains(t, err.Error(), "workspace backend unreachable")
}

func TestTemporaryDocumentResolvesLegacyProviderPath(t *testing.T) {
	ctx := context.Background()
	catalog, globalFS, _ := newWorkspaceBackendStack(t)
	resolver := &stubStorageResolver{svc: globalFS, provider: "s3"}
	svc := &temporaryDocumentService{
		fileService:     globalFS,
		storageResolver: resolver,
		resourceCatalog: catalog,
	}
	resolved := svc.resolveFileServiceForRef(ctx, 7, "s3://bucket/tenant/exports/file.png")
	require.Equal(t, globalFS, resolved)
	require.Equal(t, "s3", resolver.lastProvider, "legacy provider-scheme paths resolve by provider")
}
