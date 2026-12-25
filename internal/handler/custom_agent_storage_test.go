package handler

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type agentStorageResolverStub struct {
	interfaces.StorageBackendResolver
	backend *types.StorageBackend
	err     error
	calls   int
}

func (s *agentStorageResolverStub) ResolveBackend(
	_ context.Context, tenant *types.Tenant, backendID, provider string,
) (*types.StorageBackend, error) {
	s.calls++
	if tenant == nil || tenant.ID != 12 {
		panic("unexpected tenant")
	}
	if backendID != "backend-1" {
		panic("unexpected backend id")
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.backend, nil
}

func (s *agentStorageResolverStub) ResolveFileService(
	context.Context, *types.Tenant, string, string, string,
) (interfaces.FileService, string, error) {
	panic("ResolveFileService should not be called while validating an agent")
}

func TestValidateAgentImageStorageBackend(t *testing.T) {
	ctx := context.WithValue(context.Background(), types.TenantInfoContextKey, &types.Tenant{ID: 12})

	t.Run("empty follows workspace default", func(t *testing.T) {
		resolver := &agentStorageResolverStub{}
		h := &CustomAgentHandler{storageResolver: resolver}
		cfg := types.CustomAgentConfig{}
		if err := h.validateAgentImageStorageBackend(ctx, &cfg, ""); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resolver.calls != 0 {
			t.Fatalf("resolver should not be called for an empty id, calls=%d", resolver.calls)
		}
	})

	t.Run("existing backend accepted", func(t *testing.T) {
		resolver := &agentStorageResolverStub{backend: &types.StorageBackend{ID: "backend-1"}}
		h := &CustomAgentHandler{storageResolver: resolver}
		cfg := types.CustomAgentConfig{ImageStorageBackendID: " backend-1 "}
		if err := h.validateAgentImageStorageBackend(ctx, &cfg, ""); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.ImageStorageBackendID != "backend-1" {
			t.Fatalf("id should be trimmed, got %q", cfg.ImageStorageBackendID)
		}
	})

	t.Run("unresolvable backend rejected", func(t *testing.T) {
		resolver := &agentStorageResolverStub{err: context.DeadlineExceeded}
		h := &CustomAgentHandler{storageResolver: resolver}
		cfg := types.CustomAgentConfig{ImageStorageBackendID: "backend-1"}
		if err := h.validateAgentImageStorageBackend(ctx, &cfg, ""); err == nil {
			t.Fatal("expected an error for an unresolvable backend")
		}
	})

	t.Run("stored id is not rechecked", func(t *testing.T) {
		resolver := &agentStorageResolverStub{err: context.DeadlineExceeded}
		h := &CustomAgentHandler{storageResolver: resolver}
		cfg := types.CustomAgentConfig{ImageStorageBackendID: "backend-1"}
		if err := h.validateAgentImageStorageBackend(ctx, &cfg, "backend-1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resolver.calls != 0 {
			t.Fatalf("resolver should not be called for an unchanged id, calls=%d", resolver.calls)
		}
	})
}
