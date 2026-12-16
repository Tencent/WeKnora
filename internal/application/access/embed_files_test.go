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
// fixed, so the "all KBs" branch covers the success, denial and members-only
// paths.
type tenantWideBindings struct {
	bound bool
	kbIDs []string
}

func (b *tenantWideBindings) IsReferencedByKnowledgeBase(context.Context, uint64, string, string) (bool, error) {
	return b.bound, nil
}

func (b *tenantWideBindings) ListKnowledgeBaseIDsReferencedByTenant(
	context.Context, uint64, string,
) ([]string, error) {
	if b.kbIDs != nil {
		return b.kbIDs, nil
	}
	if b.bound {
		return []string{"kb"}, nil
	}
	return nil, nil
}

// embedMembers marks KBs as members-only for the anonymous surface filter.
type embedMembers struct {
	membersOnly map[string]bool
	err         error
}

func (m *embedMembers) LoadKBACL(_ context.Context, kbID string) (*types.KBAccessRecord, error) {
	if m.err != nil {
		return nil, m.err
	}
	visibility := types.KBVisibilityTenant
	if m.membersOnly[kbID] {
		visibility = types.KBVisibilityMembers
	}
	return &types.KBAccessRecord{ID: kbID, Visibility: visibility}, nil
}

func (m *embedMembers) MemberRole(context.Context, string, string) (types.OrgMemberRole, error) {
	return "", nil
}

func (m *embedMembers) MemberKBIDs(context.Context, uint64, string) ([]string, error) {
	return nil, nil
}

func TestResolveEmbedFileRequiresAllowedScopeAndKBBinding(t *testing.T) {
	const tenant = uint64(7)
	resource := &types.StoredResource{TenantID: tenant, PhysicalPath: "local://7/exports/chart.png"}
	catalog := embedCatalog{resource: resource, path: resource.PhysicalPath}

	t.Run("denied scope", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{},
			resource.PhysicalPath, catalog, &embedBindings{allowedKB: "kb"}, nil, nil)
		require.ErrorIs(t, err, ErrForbidden)
	})

	t.Run("unregistered reference", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, resource.PhysicalPath,
			embedCatalog{path: resource.PhysicalPath}, &embedBindings{allowedKB: "kb"}, nil, nil)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("foreign workspace resource", func(t *testing.T) {
		foreign := embedCatalog{
			resource: &types.StoredResource{TenantID: 8, PhysicalPath: "local://8/exports/chart.png"},
			path:     "local://8/exports/chart.png",
		}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, "local://8/exports/chart.png",
			foreign, &embedBindings{allowedKB: "kb"}, nil, nil)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("selected KBs must contain the binding", func(t *testing.T) {
		bindings := &embedBindings{allowedKB: "kb-allowed"}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"kb-other"}},
			resource.PhysicalPath, catalog, bindings, &tenantWideBindings{bound: true}, nil)
		require.ErrorIs(t, err, ErrForbidden)

		file, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"kb-allowed"}},
			resource.PhysicalPath, catalog, bindings, &tenantWideBindings{bound: true}, nil)
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)
		require.Equal(t, "kb-allowed", bindings.queried)
	})

	t.Run("tenant-wide scope needs the tenant lookup", func(t *testing.T) {
		_, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog, &embedBindings{allowedKB: "kb"}, nil, nil)
		require.ErrorIs(t, err, ErrForbidden, "a catalog without the tenant-wide lookup must fail closed")

		tenantBindings := &tenantWideBindings{bound: true}
		file, err := ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog, tenantBindings, tenantBindings, nil)
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)

		_, err = ResolveEmbedFile(context.Background(), tenant, types.EmbedFileScope{Allowed: true},
			resource.PhysicalPath, catalog,
			&tenantWideBindings{bound: false}, &tenantWideBindings{bound: false}, nil)
		require.ErrorIs(t, err, ErrForbidden)
	})
}

func TestResolveEmbedFileNeverServesMembersOnlyBindings(t *testing.T) {
	const tenant = uint64(7)
	resource := &types.StoredResource{TenantID: tenant, PhysicalPath: "local://7/exports/chart.png"}
	catalog := embedCatalog{resource: resource, path: resource.PhysicalPath}
	members := &embedMembers{membersOnly: map[string]bool{"members-kb": true}}

	t.Run("explicit scope made only of members KBs is a 404", func(t *testing.T) {
		bindings := &embedBindings{allowedKB: "members-kb"}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"members-kb"}},
			resource.PhysicalPath, catalog, bindings, nil, members)
		require.ErrorIs(t, err, ErrNotFound,
			"an anonymous visitor must not distinguish a members-only file from a missing one")
	})

	t.Run("members KB is skipped in a mixed scope", func(t *testing.T) {
		bindings := &embedBindings{allowedKB: "open-kb"}
		file, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"members-kb", "open-kb"}},
			resource.PhysicalPath, catalog, bindings, nil, members)
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)
		require.Equal(t, "open-kb", bindings.queried, "members KBs must be filtered before the binding probe")
	})

	t.Run("tenant-wide binding only into a members KB is a 404", func(t *testing.T) {
		bindings := &tenantWideBindings{kbIDs: []string{"members-kb"}}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, resource.PhysicalPath,
			catalog, bindings, bindings, members)
		require.ErrorIs(t, err, ErrNotFound)
	})

	t.Run("tenant-wide binding into a mix of KBs stays servable", func(t *testing.T) {
		bindings := &tenantWideBindings{kbIDs: []string{"members-kb", "open-kb"}}
		file, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true}, resource.PhysicalPath,
			catalog, bindings, bindings, members)
		require.NoError(t, err)
		require.Equal(t, tenant, file.OwnerTenantID)
	})

	t.Run("visibility lookup failure fails closed", func(t *testing.T) {
		bindings := &embedBindings{allowedKB: "open-kb"}
		_, err := ResolveEmbedFile(context.Background(), tenant,
			types.EmbedFileScope{Allowed: true, KnowledgeBaseIDs: []string{"open-kb"}},
			resource.PhysicalPath, catalog, bindings, nil,
			&embedMembers{err: context.DeadlineExceeded})
		require.ErrorIs(t, err, ErrForbidden)
	})
}
