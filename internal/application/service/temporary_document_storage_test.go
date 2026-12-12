package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	files "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
)

type stubTempDocStorageResolver struct {
	interfaces.StorageBackendResolver
	defaultBackendID string
	backends         map[string]interfaces.FileService
	lastBackendID    string
	lastProvider     string
}

func (r *stubTempDocStorageResolver) ResolveFileService(
	_ context.Context,
	_ *types.Tenant,
	backendID, provider, _ string,
) (interfaces.FileService, string, error) {
	r.lastBackendID = backendID
	r.lastProvider = provider
	key := strings.TrimSpace(backendID)
	if key == "" {
		key = r.defaultBackendID
	}
	if svc, ok := r.backends[key]; ok {
		return svc, provider, nil
	}
	return nil, "", os.ErrNotExist
}

type stubTempDocRepo struct {
	interfaces.TemporaryDocumentRepository
	docs       map[string]*types.TemporaryDocument
	readyText  string
	readyCalls int
}

func (r *stubTempDocRepo) Create(_ context.Context, doc *types.TemporaryDocument) error {
	r.docs[doc.ID] = doc
	return nil
}

func (r *stubTempDocRepo) GetByID(_ context.Context, _ uint64, id string) (*types.TemporaryDocument, error) {
	return r.docs[id], nil
}

func (r *stubTempDocRepo) GetScoped(_ context.Context, _ uint64, _, id string) (*types.TemporaryDocument, error) {
	return r.docs[id], nil
}

func (r *stubTempDocRepo) DeleteScoped(_ context.Context, _ uint64, _, id string) error {
	delete(r.docs, id)
	return nil
}

func (r *stubTempDocRepo) MarkProcessing(context.Context, uint64, string, time.Time) error {
	return nil
}

func (r *stubTempDocRepo) MarkReady(
	_ context.Context,
	_ uint64,
	_ string,
	content string,
	_ types.JSON,
	_ types.JSON,
	_ types.JSON,
	_ int,
	_ int,
	_ time.Time,
) error {
	r.readyCalls++
	r.readyText = content
	return nil
}

type stubTempDocTaskEnqueuer struct{}

func (stubTempDocTaskEnqueuer) Enqueue(*asynq.Task, ...asynq.Option) (*asynq.TaskInfo, error) {
	return &asynq.TaskInfo{ID: "task-1"}, nil
}

type stubTempDocTenantSvc struct {
	interfaces.TenantService
	tenants map[uint64]*types.Tenant
}

func (s *stubTempDocTenantSvc) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	return s.tenants[id], nil
}

func TestTemporaryDocumentUsesStorageResolverAcrossLifecycle(t *testing.T) {
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)

	staticDir := t.TempDir()
	remoteDir := t.TempDir()
	staticFS := files.NewResourceCatalogFileService(files.NewLocalFileService(staticDir, ""), catalog)
	remoteFS := files.NewResourceCatalogFileService(
		files.NewBackendScopedFileService("remote-backend", files.NewLocalFileService(remoteDir, "")),
		catalog,
	)

	resolver := &stubTempDocStorageResolver{
		defaultBackendID: "remote-backend",
		backends: map[string]interfaces.FileService{
			"remote-backend": remoteFS,
		},
	}
	repo := &stubTempDocRepo{docs: map[string]*types.TemporaryDocument{}}
	svc := NewTemporaryDocumentService(
		repo,
		staticFS,
		resolver,
		catalog,
		nil,
		nil,
		nil,
		&stubTempDocTenantSvc{tenants: map[uint64]*types.Tenant{7: {ID: 7}}},
		stubTempDocTaskEnqueuer{},
		nil,
	)

	content := []byte("hello from tenant backend")
	doc, err := svc.Create(
		ctx,
		7,
		"session-1",
		"notes.txt",
		"text/plain",
		int64(len(content)),
		bytes.NewReader(content),
		types.TemporaryDocumentCreateOptions{ParserEngine: "auto"},
	)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(doc.ResourceRef, types.ResourceScheme))

	// Stored in remoteDir rather than staticDir.
	staticMatches, err := filepath.Glob(filepath.Join(staticDir, "*", "*", "*"))
	require.NoError(t, err)
	require.Empty(t, staticMatches)
	remoteMatches, err := filepath.Glob(filepath.Join(remoteDir, "*", "*", "*"))
	require.NoError(t, err)
	require.Len(t, remoteMatches, 1)

	// OpenFile reads through resolved backend.
	rc, name, err := svc.OpenFile(ctx, 7, "session-1", doc.ID)
	require.NoError(t, err)
	require.Equal(t, "notes.txt", name)
	got, err := io.ReadAll(rc)
	require.NoError(t, rc.Close())
	require.NoError(t, err)
	require.Equal(t, content, got)

	// Process (parse) reads through resolved backend.
	payload, err := json.Marshal(types.TemporaryDocumentTaskPayload{TenantID: 7, DocumentID: doc.ID})
	require.NoError(t, err)
	require.NoError(t, svc.Process(ctx, asynq.NewTask("parse", payload)))
	require.Equal(t, 1, repo.readyCalls)
	require.Equal(t, string(content), repo.readyText)

	// Delete resolves backend before releasing catalog row and removes physical bytes.
	require.NoError(t, svc.Delete(ctx, 7, "session-1", doc.ID))
	remoteMatchesAfterDelete, err := filepath.Glob(filepath.Join(remoteDir, "*", "*", "*"))
	require.NoError(t, err)
	require.Empty(t, remoteMatchesAfterDelete)
}

func TestTemporaryDocumentReadsCrossBackendDeduplicatedResource(t *testing.T) {
	ctx := context.Background()
	catalog, _ := newResourceCatalogForTest(t)

	staticDir := t.TempDir()
	secondaryDir := t.TempDir()
	staticFS := files.NewResourceCatalogFileService(files.NewLocalFileService(staticDir, ""), catalog)
	secondaryFS := files.NewResourceCatalogFileService(
		files.NewBackendScopedFileService("secondary-backend", files.NewLocalFileService(secondaryDir, "")),
		catalog,
	)

	// Simulate an existing resource stored on secondary-backend (e.g. from KB ingestion).
	payloadBytes := []byte("deduplicated cross-backend text")
	existingRef, err := secondaryFS.SaveBytes(ctx, payloadBytes, 7, "existing.txt", false)
	require.NoError(t, err)

	resolver := &stubTempDocStorageResolver{
		defaultBackendID: "static-backend",
		backends: map[string]interfaces.FileService{
			"static-backend":    staticFS,
			"secondary-backend": secondaryFS,
		},
	}
	repo := &stubTempDocRepo{docs: map[string]*types.TemporaryDocument{
		"doc-dedup": {
			ID:          "doc-dedup",
			TenantID:    7,
			SessionID:   "session-2",
			ResourceRef: existingRef,
			FileName:    "existing.txt",
			FileType:    ".txt",
			Status:      types.TemporaryDocumentStatusUploaded,
		},
	}}
	svc := NewTemporaryDocumentService(
		repo,
		staticFS,
		resolver,
		catalog,
		nil,
		nil,
		nil,
		&stubTempDocTenantSvc{tenants: map[uint64]*types.Tenant{7: {ID: 7}}},
		stubTempDocTaskEnqueuer{},
		nil,
	)

	rc, _, err := svc.OpenFile(ctx, 7, "session-2", "doc-dedup")
	require.NoError(t, err)
	got, err := io.ReadAll(rc)
	require.NoError(t, rc.Close())
	require.NoError(t, err)
	require.Equal(t, payloadBytes, got)

	taskPayload, err := json.Marshal(types.TemporaryDocumentTaskPayload{TenantID: 7, DocumentID: "doc-dedup"})
	require.NoError(t, err)
	require.NoError(t, svc.Process(ctx, asynq.NewTask("parse", taskPayload)))
	require.Equal(t, 1, repo.readyCalls)
	require.Equal(t, string(payloadBytes), repo.readyText)
	require.Equal(t, "secondary-backend", resolver.lastBackendID)
}
