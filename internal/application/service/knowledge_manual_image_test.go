package service

import (
	"context"
	"errors"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type manualImageStorage struct {
	interfaces.FileService
	tenant uint64
	calls  int
	err    error
}

func (s *manualImageStorage) SaveBytes(
	_ context.Context, _ []byte, tenant uint64, _ string, temporary bool,
) (string, error) {
	s.calls++
	s.tenant = tenant
	if temporary {
		return "", errors.New("manual images must be persistent")
	}
	return contentRef("m"), s.err
}

type manualImageCatalog struct {
	resolvingCatalog
	err error
}

func (c *manualImageCatalog) Bind(ctx context.Context, ref, ownerType, ownerID, relation string) error {
	if c.err != nil {
		return c.err
	}
	return c.resolvingCatalog.Bind(ctx, ref, ownerType, ownerID, relation)
}

func manualImageFixture(t *testing.T) (
	*knowledgeService, context.Context, *types.Knowledge, *manualImageStorage, *manualImageCatalog,
) {
	t.Helper()
	kb := &types.KnowledgeBase{ID: "kb-1", TenantID: 7}
	knowledge := &types.Knowledge{ID: "manual-1", Type: types.KnowledgeTypeManual, TenantID: 7, KnowledgeBaseID: kb.ID}
	storage := &manualImageStorage{}
	catalog := &manualImageCatalog{}
	svc := &knowledgeService{
		repo:       &embedFailureKnowledgeRepo{knowledge: knowledge},
		kbService:  &reparseFailureKBService{kb: kb},
		tenantRepo: &inlineImageTenantRepo{tenant: &types.Tenant{ID: 7}},
		fileSvc:    storage, resourceCatalog: catalog,
	}
	ctx, err := access.WithKBTaskWrite(context.Background(), kb, 7)
	require.NoError(t, err)
	return svc, ctx, knowledge, storage, catalog
}

func TestUploadManualImageBindsPersistentImageToDocument(t *testing.T) {
	svc, ctx, knowledge, storage, catalog := manualImageFixture(t)
	ref, err := svc.UploadManualImage(ctx, knowledge.ID, inlineImageTestPNG(t))
	require.NoError(t, err)
	require.Equal(t, contentRef("m"), ref)
	require.Equal(t, uint64(7), storage.tenant)
	require.Len(t, catalog.binds, 1)
	require.Equal(t,
		bindCall{ref, types.ResourceOwnerKnowledge, knowledge.ID, types.ResourceRelationAttachment}, catalog.binds[0])
}

func TestUploadManualImageRejectsInvalidInputBeforeStorage(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty": nil, "text": []byte("not an image"),
		"svg":       []byte(`<svg onload="alert(1)"/>`),
		"oversized": make([]byte, manualImageMaxBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			svc, ctx, k, storage, catalog := manualImageFixture(t)
			_, err := svc.UploadManualImage(ctx, k.ID, data)
			require.Error(t, err)
			require.Zero(t, storage.calls)
			require.Empty(t, catalog.binds)
		})
	}
}

func TestUploadManualImageRequiresManualDocumentAndWriteGrant(t *testing.T) {
	for _, kind := range []string{"file", "no-grant", "wrong-document", "moving"} {
		t.Run(kind, func(t *testing.T) {
			svc, ctx, k, storage, catalog := manualImageFixture(t)
			id := k.ID
			switch kind {
			case "file":
				k.Type = "file"
			case "no-grant":
				ctx = types.WithExecutionTenant(context.Background(), 7)
			case "wrong-document":
				id = "other"
			case "moving":
				k.Metadata = types.JSON(`{"_knowledge_transfer":{"operation":"move","phase":"moving"}}`)
			}
			_, err := svc.UploadManualImage(ctx, id, inlineImageTestPNG(t))
			require.Error(t, err)
			require.Zero(t, storage.calls)
			require.Empty(t, catalog.binds)
		})
	}
}

func TestUploadManualImageReportsStorageAndBindingFailures(t *testing.T) {
	for _, stage := range []string{"storage", "binding"} {
		t.Run(stage, func(t *testing.T) {
			svc, ctx, k, storage, catalog := manualImageFixture(t)
			cause := errors.New("temporary failure")
			if stage == "storage" {
				storage.err = cause
			} else {
				catalog.err = cause
			}
			ref, err := svc.UploadManualImage(ctx, k.ID, inlineImageTestPNG(t))
			require.ErrorIs(t, err, cause)
			require.Empty(t, ref)
			require.Empty(t, catalog.binds)
		})
	}
}

func TestUploadManualImageHonorsWorkspaceQuota(t *testing.T) {
	svc, ctx, k, storage, _ := manualImageFixture(t)
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{ID: 7, StorageQuota: 100, StorageUsed: 100})
	_, err := svc.UploadManualImage(ctx, k.ID, inlineImageTestPNG(t))
	require.ErrorContains(t, err, "Storage quota exceeded")
	require.Zero(t, storage.calls)
}
