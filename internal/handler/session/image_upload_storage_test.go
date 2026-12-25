package session

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type imageStorageCall struct {
	backendID string
	provider  string
}

type imageStorageResolverStub struct {
	interfaces.StorageBackendResolver
	resolve func(backendID, provider string) (interfaces.FileService, string, error)
	calls   []imageStorageCall
}

func (s *imageStorageResolverStub) ResolveFileService(
	_ context.Context, _ *types.Tenant, backendID, provider, _ string,
) (interfaces.FileService, string, error) {
	s.calls = append(s.calls, imageStorageCall{backendID: backendID, provider: provider})
	return s.resolve(backendID, provider)
}

func (s *imageStorageResolverStub) ResolveBackend(
	context.Context, *types.Tenant, string, string,
) (*types.StorageBackend, error) {
	return nil, nil
}

func imageUploadTenantCtx() context.Context {
	return context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{ID: 10})
}

func TestResolveImageFileService_UsesAgentBackend(t *testing.T) {
	globalFS := &fakeArtifactFileService{}
	backendFS := &fakeArtifactFileService{}
	resolver := &imageStorageResolverStub{
		resolve: func(backendID, provider string) (interfaces.FileService, string, error) {
			return backendFS, "cos", nil
		},
	}
	h := &Handler{fileService: globalFS, storageResolver: resolver}

	got := h.resolveImageFileService(imageUploadTenantCtx(), "backend-1", "cos")
	if got != backendFS {
		t.Fatalf("expected the agent backend file service, got %#v", got)
	}
	if len(resolver.calls) != 1 || resolver.calls[0].backendID != "backend-1" {
		t.Fatalf("unexpected resolve calls: %+v", resolver.calls)
	}
}

func TestResolveImageFileService_BackendFailureFallsBackToWorkspaceDefault(t *testing.T) {
	globalFS := &fakeArtifactFileService{}
	defaultFS := &fakeArtifactFileService{}
	resolver := &imageStorageResolverStub{
		resolve: func(backendID, provider string) (interfaces.FileService, string, error) {
			if backendID != "" {
				return nil, "", stderrors.New("backend disabled")
			}
			return defaultFS, "local", nil
		},
	}
	h := &Handler{fileService: globalFS, storageResolver: resolver}

	got := h.resolveImageFileService(imageUploadTenantCtx(), "deleted-backend", "")
	if got != defaultFS {
		t.Fatalf("expected workspace default file service, got %#v", got)
	}
	if len(resolver.calls) != 2 {
		t.Fatalf("expected 2 resolve calls, got %+v", resolver.calls)
	}
	if resolver.calls[1].backendID != "" || resolver.calls[1].provider != "" {
		t.Fatalf("fallback must clear backend/provider, got %+v", resolver.calls[1])
	}
}

func TestResolveImageFileService_AllResolveFailuresFallBackToProcess(t *testing.T) {
	globalFS := &fakeArtifactFileService{}
	resolver := &imageStorageResolverStub{
		resolve: func(backendID, provider string) (interfaces.FileService, string, error) {
			return nil, "", stderrors.New("storage unavailable")
		},
	}
	h := &Handler{fileService: globalFS, storageResolver: resolver}

	got := h.resolveImageFileService(imageUploadTenantCtx(), "backend-1", "")
	if got != globalFS {
		t.Fatalf("expected process file service fallback, got %#v", got)
	}
}
