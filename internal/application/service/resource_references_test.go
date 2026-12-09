package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

func TestKBFileBindingRequiresLiveKnowledgeInExactKB(t *testing.T) {
	catalog, db := newResourceCatalogForTest(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}, &types.WikiPage{}))
	ctx := context.Background()
	ref, err := catalog.Register(ctx, 7, "local://7/exports/image.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	require.NoError(t, db.Create(&types.KnowledgeBase{ID: "kb", TenantID: 7}).Error)
	knowledge := &types.Knowledge{ID: "doc", TenantID: 7, KnowledgeBaseID: "kb", Type: "file"}
	require.NoError(t, db.Create(knowledge).Error)
	require.NoError(
		t,
		catalog.Bind(ctx, ref, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationExtractedImage),
	)
	lookup := catalog.(interfaces.KBResourceLookup)
	for _, reference := range []string{ref, "local://7/exports/image.png"} {
		ok, err := lookup.IsReferencedByKnowledgeBase(ctx, 7, "kb", reference)
		require.NoError(t, err)
		require.True(t, ok)
		ok, err = lookup.IsReferencedByKnowledgeBase(ctx, 7, "other-kb", reference)
		require.NoError(t, err)
		require.False(t, ok)
	}
	require.NoError(t, db.Delete(knowledge).Error)
	ok, err := lookup.IsReferencedByKnowledgeBase(ctx, 7, "kb", ref)
	require.NoError(t, err)
	require.False(t, ok, "a stale binding cannot authorize a deleted document")
}

func TestKBFileLegacyTextReferencesDoNotAuthorizeFiles(t *testing.T) {
	catalog, db := newResourceCatalogForTest(t)
	require.NoError(t, db.AutoMigrate(&types.KnowledgeBase{}, &types.Knowledge{}, &types.Chunk{}, &types.WikiPage{}))
	lookup := catalog.(interfaces.KBResourceLookup)
	const reference = "local://7/exports/image.png"
	chunk := &types.Chunk{
		ID:              "chunk",
		TenantID:        7,
		KnowledgeBaseID: "kb",
		Content:         "![image](" + reference + ".private)",
	}
	require.NoError(t, db.Create(chunk).Error)
	ok, err := lookup.IsReferencedByKnowledgeBase(context.Background(), 7, "kb", reference)
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, db.Model(chunk).Update("image_info", `[{"url":"`+reference+`"}]`).Error)
	ok, err = lookup.IsReferencedByKnowledgeBase(context.Background(), 7, "kb", reference)
	require.NoError(t, err)
	require.False(t, ok, "text is not an ownership binding")
	require.NoError(t, db.Delete(chunk).Error)
	ok, err = lookup.IsReferencedByKnowledgeBase(context.Background(), 7, "kb", reference)
	require.NoError(t, err)
	require.False(t, ok)
	page := &types.WikiPage{ID: "page", TenantID: 7, KnowledgeBaseID: "kb", Content: "![image](" + reference + ")"}
	require.NoError(t, db.Create(page).Error)
	ok, err = lookup.IsReferencedByKnowledgeBase(context.Background(), 7, "kb", reference)
	require.NoError(t, err)
	require.False(t, ok, "text is not an ownership binding")
	ok, err = lookup.IsReferencedByKnowledgeBase(context.Background(), 8, "kb", reference)
	require.NoError(t, err)
	require.False(t, ok)
}

type faqBindingIndexSpy struct {
	writeIndexSpy
}

func (*faqBindingIndexSpy) EstimateStorageSize(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) int64 {
	return 0
}

func (*faqBindingIndexSpy) BatchIndex(
	context.Context, embedding.Embedder, []*types.IndexInfo, []types.RetrieverType,
) error {
	return nil
}

func (*faqBindingIndexSpy) DeleteByChunkIDList(context.Context, []string, int, string) error {
	return nil
}

type faqBindingChunkService struct {
	interfaces.ChunkService
	repo interfaces.ChunkRepository
}

func (s *faqBindingChunkService) CreateChunks(ctx context.Context, chunks []*types.Chunk) error {
	return s.repo.CreateChunks(ctx, chunks)
}

func (s *faqBindingChunkService) UpdateChunk(ctx context.Context, chunk *types.Chunk) error {
	return s.repo.UpdateChunk(ctx, chunk)
}

func TestFAQWritesBindSameWorkspaceAnswerResourcesAndSkipCrossWorkspaceEditors(t *testing.T) {
	f := newFAQAdmissionFixture(t)
	require.NoError(t, f.db.AutoMigrate(&types.Tenant{}, &types.KnowledgeBase{}, &types.StoredResource{}, &types.ResourceBinding{}))
	require.NoError(t, f.db.Create(&types.Tenant{ID: f.kb.TenantID}).Error)
	require.NoError(t, f.db.Create(f.kb).Error)

	catalog := NewResourceCatalog(repository.NewResourceRepository(f.db))
	lookup := catalog.(interfaces.KBResourceLookup)
	f.svc.resourceCatalog = catalog
	f.svc.chunkService = &faqBindingChunkService{repo: f.chunks}
	f.svc.modelService = imageEditModels{embedding: &imageEditEmbedding{}}
	f.svc.retrieveEngine = &fakeFanoutRegistry{
		byStore: map[string]interfaces.RetrieveEngineService{*f.kb.VectorStoreID: &faqBindingIndexSpy{}},
	}

	bg := context.Background()
	createRef, err := catalog.Register(bg, 7, "local://7/faq/create.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	updateRef, err := catalog.Register(bg, 7, "local://7/faq/update.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	importRef, err := catalog.Register(bg, 7, "local://7/faq/import.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	dryRunRef, err := catalog.Register(bg, 7, "local://7/faq/dryrun.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)
	foreignEditRef, err := catalog.Register(bg, 7, "local://7/faq/private-owner.png", interfaces.ResourceRegistration{})
	require.NoError(t, err)

	ownerBase := types.WithCaller(bg, types.Caller{TenantID: 7, UserID: "owner", Role: types.TenantRoleAdmin})
	ownerGrant := &access.KBAccess{
		KnowledgeBase:     f.kb,
		Caller:            types.CallerFromContext(ownerBase),
		EffectiveTenantID: 7,
		Permission:        types.OrgRoleAdmin,
	}
	ownerCtx := context.WithValue(ownerGrant.Context(ownerBase), types.TenantInfoContextKey, &types.Tenant{ID: 7})

	// 1. Same-workspace CreateFAQEntry binds the answer image to faqKnowledge.
	created, err := f.svc.CreateFAQEntry(ownerCtx, f.kb.ID, &types.FAQEntryPayload{
		StandardQuestion: "如何配置共享空间图片？",
		Answers:          []string{"参考示意图 ![](" + createRef + ")"},
	})
	require.NoError(t, err)
	ok, err := lookup.IsReferencedByKnowledgeBase(bg, 7, f.kb.ID, createRef)
	require.NoError(t, err)
	require.True(t, ok, "CreateFAQEntry must establish a live resource_bindings row")

	// 2. Same-workspace UpdateFAQEntry binds newly added answer images.
	_, err = f.svc.UpdateFAQEntry(ownerCtx, f.kb.ID, created.ID, &types.FAQEntryPayload{
		StandardQuestion: "如何配置共享空间图片？",
		Answers:          []string{"更新后示意图 ![](" + updateRef + ")"},
	})
	require.NoError(t, err)
	ok, err = lookup.IsReferencedByKnowledgeBase(bg, 7, f.kb.ID, updateRef)
	require.NoError(t, err)
	require.True(t, ok, "UpdateFAQEntry must establish a live resource_bindings row")

	// 3. Dry-run UpsertFAQEntries must NOT bind; non-dry-run binds.
	_, err = f.svc.UpsertFAQEntries(ownerCtx, f.kb.ID, &types.FAQBatchUpsertPayload{
		TaskID: "faq-dry-run-task",
		Mode:   types.FAQBatchModeAppend,
		DryRun: true,
		Entries: []types.FAQEntryPayload{{
			StandardQuestion: "试运行条目",
			Answers:          []string{"![](" + dryRunRef + ")"},
		}},
	})
	require.NoError(t, err)
	ok, err = lookup.IsReferencedByKnowledgeBase(bg, 7, f.kb.ID, dryRunRef)
	require.NoError(t, err)
	require.False(t, ok, "dry-run FAQ import must not bind resources")

	f.mini.FlushAll()
	_, err = f.svc.UpsertFAQEntries(ownerCtx, f.kb.ID, &types.FAQBatchUpsertPayload{
		TaskID: "faq-real-import-task",
		Mode:   types.FAQBatchModeAppend,
		DryRun: false,
		Entries: []types.FAQEntryPayload{{
			StandardQuestion: "批量导入条目",
			Answers:          []string{"![](" + importRef + ")"},
		}},
	})
	require.NoError(t, err)
	ok, err = lookup.IsReferencedByKnowledgeBase(bg, 7, f.kb.ID, importRef)
	require.NoError(t, err)
	require.True(t, ok, "non-dry-run UpsertFAQEntries must bind same-workspace answer resources")

	// 4. Cross-workspace editor (f.ctx has Caller.TenantID=1, KB.TenantID=7)
	// must NOT claim an unshared owner-tenant handle by pasting it into an FAQ answer.
	_, err = f.svc.CreateFAQEntry(f.ctx, f.kb.ID, &types.FAQEntryPayload{
		StandardQuestion: "跨空间协作者提交的问题",
		Answers:          []string{"尝试引用属主私有图 ![](" + foreignEditRef + ")"},
	})
	require.NoError(t, err)
	ok, err = lookup.IsReferencedByKnowledgeBase(bg, 7, f.kb.ID, foreignEditRef)
	require.NoError(t, err)
	require.False(t, ok, "cross-workspace editor must not bind owner-tenant handles")
}
