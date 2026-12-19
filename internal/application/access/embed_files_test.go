package access

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type embedCatalog struct {
	resource *types.StoredResource
	path     string
}

func (c embedCatalog) ResolvePath(_ context.Context, _ string) (string, *types.StoredResource, error) {
	return c.path, c.resource, nil
}

// embedBindings authorizes a file only while it is bound to allowedKB, so the
// selected-KB branch is exercised against a binding the channel may not read.
type embedBindings struct {
	allowedKB string
	queried   string
}

func (b *embedBindings) IsReferencedByKnowledgeBase(_ context.Context, _ uint64, kb, _ string) (bool, error) {
	b.queried = kb
	return kb == b.allowedKB, nil
}

// tenantWideBindings is a TenantKBResourceLookup whose tenant-wide answer is
// fixed, so the "all KBs" branch covers both the success and denial paths.
type tenantWideBindings struct {
	bound bool
}

func (b *tenantWideBindings) IsReferencedByKnowledgeBase(context.Context, uint64, string, string) (bool, error) {
	return b.bound, nil
}

func (b *tenantWideBindings) IsReferencedByTenantKnowledgeBase(context.Context, uint64, string) (bool, error) {
	return b.bound, nil
}

func TestResolveEmbedFileRequiresAllowedScopeAndKBBinding(t *testing.T) {
	const tenant = uint64(7)
	resource := &types.StoredResource{TenantID: tenant, PhysicalPath: "local://7/exports/chart.png"}
	catalog := embedCatalog{resource: resource, path: resource.PhysicalPath}

	t.Run("denied scope", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{},
			resource.PhysicalPath, catalog, &embedBindings{allowedKB: "kb"}, nil)
		require.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("unregistered reference", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, resource.PhysicalPath,
			embedCatalog{path: resource.PhysicalPath}, &embedBindings{allowedKB: "kb"}, nil)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("foreign workspace resource", func(t *testing.T) {
		foreign := embedCatalog{
			resource: &types.StoredResource{TenantID: 8, PhysicalPath: "local://8/exports/chart.png"},
			path:     "local://8/exports/chart.png",
		}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, "local://8/exports/chart.png",
			foreign, &embedBindings{allowedKB: "kb"}, nil)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("selected KBs must contain the binding", func(t *testing.T) {
		bindings := &embedBindings{allowedKB: "kb-allowed"}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"kb-other"}},
			resource.PhysicalPath, catalog, bindings, &tenantWideBindings{bound: true})
		require.ErrorIs(t, err, ErrForbidden)

		file, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"kb-allowed"}},
			resource.PhysicalPath, catalog, bindings, &tenantWideBindings{bound: true})
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)
		require.Equal(t, "kb-allowed", bindings.queried)
	})

	t.Run("tenant-wide scope needs the tenant lookup", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog, &embedBindings{allowedKB: "kb"}, nil)
		require.ErrorIs(t, err, ErrForbidden, "a catalog without the tenant-wide lookup must fail closed")

		tenantBindings := &tenantWideBindings{bound: true}
		file, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog, tenantBindings, tenantBindings)
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)

		_, err = ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog,
			&tenantWideBindings{bound: false}, &tenantWideBindings{bound: false})
		require.ErrorIs(t, err, ErrForbidden)
	})
}
