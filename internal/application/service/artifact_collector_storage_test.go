package service

import (
	"context"
	stderrors "errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type artifactTenantLookupStub struct {
	interfaces.TenantService
	tenant *types.Tenant
	err    error
	gotID  uint64
}

func (s *artifactTenantLookupStub) GetTenantByID(_ context.Context, id uint64) (*types.Tenant, error) {
	s.gotID = id
	return s.tenant, s.err
}

type artifactStorageResolverStub struct {
	interfaces.StorageBackendResolver
	fs          interfaces.FileService
	err         error
	gotTenant   *types.Tenant
	gotBackend  string
	gotProvider string
	calls       int
}

func (s *artifactStorageResolverStub) ResolveFileService(
	_ context.Context, tenant *types.Tenant, backendID, provider, _ string,
) (interfaces.FileService, string, error) {
	s.calls++
	s.gotTenant = tenant
	s.gotBackend = backendID
	s.gotProvider = provider
	if s.err != nil {
		return nil, "", s.err
	}
	return s.fs, provider, nil
}

func (s *artifactStorageResolverStub) ResolveBackend(
	context.Context, *types.Tenant, string, string,
) (*types.StorageBackend, error) {
	return nil, nil
}

func newTenantStorageTestSource() *fakeSandboxSource {
	return &fakeSandboxSource{
		entries: map[string][]sandbox.RemoteDirEntry{
			"sess-1": {
				{
					Name:    "summary.txt",
					Path:    "/workspace/output/summary.txt",
					Type:    sandbox.RemoteEntryFile,
					Size:    3,
					ModTime: mustParseTime("2026-07-10T10:20:34Z"),
				},
			},
		},
		contents: map[string][]byte{"/workspace/output/summary.txt": []byte("hey")},
	}
}

func TestArtifactCollector_UsesTenantDefaultStorage(t *testing.T) {
	globalFS := &fakeFileService{}
	tenantFS := &fakeFileService{}
	tenantLookup := &artifactTenantLookupStub{tenant: &types.Tenant{ID: 42}}
	resolver := &artifactStorageResolverStub{fs: tenantFS}

	c := NewArtifactCollector(newTenantStorageTestSource(), globalFS, &fakeStore{}, nil, ArtifactCollectorConfig{MaxFileBytes: 1 << 20})
	c.tenantService = tenantLookup
	c.storageResolver = resolver

	got, err := c.Collect(context.Background(), "sess-1", "msg-1", 42, "/workspace/output")
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Collect() len = %d, want 1", len(got))
	}
	if len(tenantFS.saved) != 1 || len(globalFS.saved) != 0 {
		t.Fatalf("expected tenant storage to save and global to stay empty: tenant=%d global=%d",
			len(tenantFS.saved), len(globalFS.saved))
	}
	if tenantLookup.gotID != 42 || resolver.gotTenant == nil || resolver.gotTenant.ID != 42 {
		t.Fatalf("resolver did not receive the session tenant: lookup=%d tenant=%+v", tenantLookup.gotID, resolver.gotTenant)
	}
	if resolver.gotBackend != "" || resolver.gotProvider != "" {
		t.Fatalf("persist must follow the workspace default, got backend=%q provider=%q",
			resolver.gotBackend, resolver.gotProvider)
	}
}

func TestArtifactCollector_FallsBackToProcessStorage(t *testing.T) {
	globalFS := &fakeFileService{}
	tenantFS := &fakeFileService{}
	resolver := &artifactStorageResolverStub{fs: tenantFS, err: stderrors.New("backend disabled")}

	c := NewArtifactCollector(newTenantStorageTestSource(), globalFS, &fakeStore{}, nil, ArtifactCollectorConfig{MaxFileBytes: 1 << 20})
	c.tenantService = &artifactTenantLookupStub{tenant: &types.Tenant{ID: 42}}
	c.storageResolver = resolver

	got, err := c.Collect(context.Background(), "sess-1", "msg-1", 42, "/workspace/output")
	if err != nil {
		t.Fatalf("Collect() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("Collect() len = %d, want 1", len(got))
	}
	if len(globalFS.saved) != 1 || len(tenantFS.saved) != 0 {
		t.Fatalf("expected fallback to process storage: global=%d tenant=%d",
			len(globalFS.saved), len(tenantFS.saved))
	}
}
