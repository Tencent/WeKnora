package storageurl

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

const (
	ownRef    = "resource://xifDo7NTSL300Lp1goVutw"
	sharedRef = "resource://aaaabbbbccccddddeeeeff"
)

type responseCatalog struct {
	*resolverResourceCatalog
	kbID string
}

func newResponseCatalog() *responseCatalog {
	resources := map[string]*types.StoredResource{
		ownRef:    {TenantID: 1, Handle: ownRef[len("resource://"):], PhysicalPath: "local://1/exports/image.png"},
		sharedRef: {TenantID: 2, Handle: sharedRef[len("resource://"):], PhysicalPath: "local://2/exports/shared.png"},
	}
	return &responseCatalog{resolverResourceCatalog: &resolverResourceCatalog{resources: resources}}
}

func (c *responseCatalog) GetMessageFileBindings(
	_ context.Context, tenantID uint64, ref, messageID string,
) (*types.MessageFileBindings, error) {
	bindings := &types.MessageFileBindings{}
	if tenantID == 2 && ref == sharedRef {
		bindings.MessageArtifact = messageID == "artifact"
		if c.kbID != "" {
			bindings.KnowledgeBaseIDs = []string{c.kbID}
		}
	}
	return bindings, nil
}

func (c *responseCatalog) IsReferencedByKnowledgeBase(
	_ context.Context, tenantID uint64, kbID, ref string,
) (bool, error) {
	return tenantID == 2 && kbID == c.kbID && ref == sharedRef, nil
}

type responseShares struct{ enabled bool }

func (s *responseShares) GetSharedAgentForTenant(
	_ context.Context, tenantID uint64, _ types.TenantRole, id string, source ...uint64,
) (*types.CustomAgent, error) {
	if !s.enabled || id != "shared" || tenantID != 1 || len(source) != 1 || source[0] != 2 {
		return nil, access.ErrForbidden
	}
	return &types.CustomAgent{TenantID: 2, Config: types.CustomAgentConfig{
		KBSelectionMode: "selected", KnowledgeBases: []string{"kb"},
	}}, nil
}

func (s *responseShares) CheckTenantKBPermission(
	_ context.Context, kbID string, tenantID uint64, _ types.TenantRole,
) (types.OrgMemberRole, bool, error) {
	return types.OrgRoleViewer, s.enabled && tenantID == 1 && kbID == "kb", nil
}

func (*responseShares) GetKnowledgeBasesByIDsOnly(context.Context, []string) ([]*types.KnowledgeBase, error) {
	return []*types.KnowledgeBase{{ID: "kb", TenantID: 2}}, nil
}

func TestPublicURLsRequireObjectAccessBeforeSigning(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1})
	ctx = types.WithExecutionTenant(ctx, 2)
	catalog := newResponseCatalog()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		ref  string
	}{
		{"missing caller", context.Background(), ownRef},
		{"missing handle", ctx, "resource://bbbbccccddddeeeeffffgg"},
		{"execution tenant only", ctx, sharedRef},
		{"legacy path", ctx, "local://2/exports/shared.png"},
		{"wrapped path", ctx, "storage://backend/s3://bucket/2/exports/shared.png"},
		{"unknown owner", ctx, "minio://bucket/unscoped.png"},
		{"embed", WithForcedHandleMode(ctx), ownRef},
		{"limited key", types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
			KnowledgeBaseIDs: types.StringArray{"kb"},
		}), ownRef},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &stubFileService{}
			w := NewRequestRewriter(tc.ctx, ModePublic, svc, nil, RequestAccess{Catalog: catalog})
			require.Equal(t, tc.ref, w.Ref(tc.ctx, tc.ref))
			require.Equal(t, tc.ref, w.CopyReferences(tc.ctx, []*types.SearchResult{{Content: tc.ref}})[0].Content)
			stream := w.ForStream(&types.Message{}).Rewriter()
			require.Equal(t, tc.ref, stream.CopyData(tc.ctx, map[string]any{"image": tc.ref})["image"])
			out := w.RewriteMessagesResponse(tc.ctx, []*types.Message{{Role: "assistant", Content: tc.ref}})
			require.Equal(t, tc.ref, out[0].Content)
			require.Zero(t, svc.calls)
		})
	}
}

func TestPublicURLsUseOwnerStorageOnlyAfterExactGrant(t *testing.T) {
	t.Setenv("APP_EXTERNAL_URL", "https://weknora.example")
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1})
	catalog := newResponseCatalog()
	catalog.kbID = "kb"
	catalog.resources[sharedRef].StorageBackendID = "owner-storage"
	calls := 0
	a := RequestAccess{Catalog: catalog, Tenants: &resolverTenantService{get: func(id uint64) (*types.Tenant, error) {
		require.Equal(t, uint64(2), id)
		return &types.Tenant{ID: id}, nil
	}}}
	storage := &resolverStorageService{resolve: func(
		_ context.Context, tenant *types.Tenant, backendID, provider string,
	) (interfaces.FileService, string, error) {
		calls++
		require.Equal(t, uint64(2), tenant.ID)
		require.Equal(t, "owner-storage", backendID)
		return filesvc.NewResourceCatalogFileService(&stubFileService{}, catalog), provider, nil
	}}
	global := &stubFileService{}
	grant := &access.KBAccess{
		Caller: types.CallerFromContext(ctx), EffectiveTenantID: 2, Permission: types.OrgRoleViewer,
		KnowledgeBase: &types.KnowledgeBase{ID: "other", TenantID: 2},
	}
	w := NewRequestRewriter(grant.Context(ctx), ModePublic, global, storage, a)
	require.Equal(t, sharedRef, w.Ref(ctx, sharedRef))
	require.Zero(t, calls)
	grant.KnowledgeBase.ID = "kb"
	w = NewRequestRewriter(grant.Context(ctx), ModePublic, global, storage, a)
	require.Equal(t, "https://weknora.example/r/resource-grant", w.Ref(ctx, sharedRef))
	require.Equal(t, 1, calls)
	require.Zero(t, global.calls)
}

func TestPublicHistoryScopesEachMessageAndPreservesUserImages(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1})
	svc := &stubFileService{}
	w := NewRequestRewriter(ctx, ModePublic, svc, nil, RequestAccess{
		Catalog: newResponseCatalog(), Agents: &responseShares{enabled: true},
	})
	now := time.Now()
	messages := []*types.Message{
		{ID: "artifact", AgentID: "shared", AgentTenantID: 2, Content: sharedRef + " " + sharedRef},
		{ID: "other", AgentID: "shared", AgentTenantID: 2, Content: sharedRef},
		{Role: "user", Content: ownRef, Images: types.MessageImages{
			{URL: ownRef, Caption: sharedRef}, {URL: sharedRef},
		}},
		{Content: ownRef, Artifacts: types.MessageArtifacts{{URL: ownRef, DeletedAt: &now}}},
	}
	out := w.RewriteMessagesResponse(ctx, messages)
	require.Equal(t, "https://cdn.example.com/"+sharedRef+" https://cdn.example.com/"+sharedRef, out[0].Content)
	require.Equal(t, sharedRef, out[1].Content)
	require.Equal(t, ownRef, out[2].Content)
	require.Equal(t, "https://cdn.example.com/"+ownRef, out[2].Images[0].URL)
	require.Equal(t, sharedRef, out[2].Images[0].Caption)
	require.Equal(t, sharedRef, out[2].Images[1].URL)
	require.Equal(t, ownRef, out[3].Content)
	require.Equal(t, ownRef, messages[2].Images[0].URL)
	require.Equal(t, 2, svc.calls)
}

func TestPublicHistoryPreservesSessionOwnedAgentArtifacts(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1})
	svc := &stubFileService{}
	w := NewRequestRewriter(ctx, ModePublic, svc, nil, RequestAccess{Catalog: newResponseCatalog()})
	now := time.Now()
	messages := []*types.Message{
		{AgentID: "shared", AgentTenantID: 2, Content: ownRef, Artifacts: types.MessageArtifacts{
			{URL: ownRef, DeletedAt: &now}, {URL: ownRef},
		}},
		{Content: "s3://bucket/1/exports/old.png", Artifacts: types.MessageArtifacts{
			{URL: "s3://bucket/1/exports/old.png", DeletedAt: &now},
		}},
	}
	out := w.RewriteMessagesResponse(ctx, messages)
	require.Equal(t, "https://cdn.example.com/"+ownRef, out[0].Content)
	require.Equal(t, messages[1].Content, out[1].Content)
	require.Equal(t, 1, svc.calls)
}

func TestPublicURLsRecheckSharedKBAndAgentBindings(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 1})
	catalog := newResponseCatalog()
	shares := &responseShares{}
	for _, tc := range []struct {
		name    string
		kbID    string
		granted bool
		wantURL bool
	}{
		{"active", "kb", true, true},
		{"revoked", "kb", false, false},
		{"unbound", "", true, false},
		{"other KB", "other", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog.kbID, shares.enabled = tc.kbID, tc.granted
			svc := &stubFileService{}
			w := NewRequestRewriter(ctx, ModePublic, svc, nil, RequestAccess{
				Catalog: catalog, Agents: shares,
				Shares: access.MessageKBShareAuthorizer{ShareGuard: shares, KBs: shares},
			})
			want := sharedRef
			if tc.wantURL {
				want = "https://cdn.example.com/" + sharedRef
			}
			references := types.References{{KnowledgeBaseID: "kb", Content: sharedRef}}
			require.Equal(t, want, w.CopyReferences(ctx, references)[0].Content)
			agent := &types.Message{AgentID: "shared", AgentTenantID: 2, Content: sharedRef}
			require.Equal(t, want, w.ForStream(agent).Rewriter().Ref(ctx, sharedRef))
			history := w.RewriteMessagesResponse(ctx, []*types.Message{
				agent, {Content: sharedRef, KnowledgeReferences: references},
			})
			require.Equal(t, want, history[0].Content)
			require.Equal(t, want, history[1].Content)
			if !tc.wantURL {
				require.Zero(t, svc.calls)
			}
		})
	}
}
