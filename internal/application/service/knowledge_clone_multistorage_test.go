package service

import (
	"encoding/json"
	"io"
	"os"
	"testing"

	"github.com/Tencent/WeKnora/internal/application/access"
	filesvc "github.com/Tencent/WeKnora/internal/application/service/file"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCloneChunkCopiesImagesAcrossStorageBackends(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	catalog, _ := newResourceCatalogForTest(t)

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	srcBackendID := "backend-src"
	dstBackendID := "backend-dst"

	srcPhysical := filesvc.NewBackendScopedFileService(srcBackendID, filesvc.NewLocalFileService(srcDir, ""))
	dstPhysical := filesvc.NewBackendScopedFileService(dstBackendID, filesvc.NewLocalFileService(dstDir, ""))
	srcSvc := filesvc.NewResourceCatalogFileService(srcPhysical, catalog)
	dstSvc := filesvc.NewResourceCatalogFileService(dstPhysical, catalog)

	f.kbs.values["kb"].StorageBackendID = &srcBackendID
	f.kbs.values["kb"].StorageProviderConfig = &types.StorageProviderConfig{Provider: "local"}
	f.kbs.values["other"].StorageBackendID = &dstBackendID
	f.kbs.values["other"].StorageProviderConfig = &types.StorageProviderConfig{Provider: "local"}

	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{srcBackendID: srcSvc, dstBackendID: dstSvc},
		providers: map[string]string{srcBackendID: "local", dstBackendID: "local"},
	}
	f.svc.resourceCatalog = catalog
	f.svc.storageResolver = resolver
	f.svc.fileSvc = panicOnDeleteFileService{}

	imgBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR-cross-storage-中文图")
	srcImgRef, err := srcSvc.SaveBytes(f.ctx, imgBytes, 7, "diagram.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		f.ctx, srcImgRef, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationExtractedImage,
	))

	// Parent text chunk embeds markdown reference; child chunk holds ImageInfo.
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").
		Update("content", "见配图 ![示意图]("+srcImgRef+")").Error)
	require.NoError(t, f.db.Create(&types.Chunk{
		ID:              "chunk-img",
		TenantID:        7,
		KnowledgeID:     "doc",
		KnowledgeBaseID: "kb",
		ChunkType:       types.ChunkTypeImageOCR,
		ParentChunkID:   "chunk",
		ImageInfo:       mustImageInfoJSON(t, []types.ImageInfo{{URL: srcImgRef, OriginalURL: srcImgRef}}),
		IsEnabled:       true,
	}).Error)

	// Prepare destination knowledge record in target KB (bound to dstBackendID).
	dstKnowledge := &types.Knowledge{
		ID:              "dst-doc",
		TenantID:        7,
		KnowledgeBaseID: "other",
		Type:            "file",
		Title:           "中文克隆文档",
		ParseStatus:     types.ParseStatusProcessing,
	}
	require.NoError(t, f.db.Create(dstKnowledge).Error)

	srcKnowledge, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)

	require.NoError(t, f.svc.CloneChunk(f.ctx, srcKnowledge, dstKnowledge))

	clonedChunks, err := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, dstKnowledge.ID)
	require.NoError(t, err)
	require.Len(t, clonedChunks, 2)

	var newImgRef, parentContent string
	for _, c := range clonedChunks {
		if c.ChunkType == types.ChunkTypeImageOCR {
			var imgs []types.ImageInfo
			require.NoError(t, json.Unmarshal([]byte(c.ImageInfo), &imgs))
			require.Len(t, imgs, 1)
			newImgRef = imgs[0].URL
			assert.Equal(t, newImgRef, imgs[0].OriginalURL)
		} else {
			parentContent = c.Content
		}
	}
	require.NotEmpty(t, newImgRef)
	assert.NotEqual(t, srcImgRef, newImgRef, "cross-backend clone must create a destination-backend resource")
	assert.Contains(t, parentContent, newImgRef, "parent markdown URL must be rewritten to new destination handle")
	assert.NotContains(t, parentContent, srcImgRef)

	// Verify the cloned resource physically lives on dstBackendID and survives
	// wiping srcDir completely.
	res, err := catalog.Resolve(f.ctx, newImgRef)
	require.NoError(t, err)
	assert.Equal(t, dstBackendID, res.StorageBackendID)

	require.NoError(t, os.RemoveAll(srcDir))
	rc, err := dstSvc.GetFile(f.ctx, newImgRef)
	require.NoError(t, err)
	gotBytes, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, imgBytes, gotBytes)
}

func TestCloneFAQKnowledgeBaseCopiesImagesAcrossStorageBackends(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	catalog, _ := newResourceCatalogForTest(t)

	srcDir := t.TempDir()
	dstDir := t.TempDir()
	srcBackendID := "faq-backend-src"
	dstBackendID := "faq-backend-dst"

	srcSvc := filesvc.NewResourceCatalogFileService(
		filesvc.NewBackendScopedFileService(srcBackendID, filesvc.NewLocalFileService(srcDir, "")), catalog,
	)
	dstSvc := filesvc.NewResourceCatalogFileService(
		filesvc.NewBackendScopedFileService(dstBackendID, filesvc.NewLocalFileService(dstDir, "")), catalog,
	)

	srcKB := f.kbs.values["kb"]
	dstKB := f.kbs.values["other"]
	srcKB.Type = types.KnowledgeBaseTypeFAQ
	dstKB.Type = types.KnowledgeBaseTypeFAQ
	srcKB.EmbeddingModelID = "faq-embed"
	dstKB.EmbeddingModelID = "faq-embed"
	srcKB.StorageBackendID = &srcBackendID
	srcKB.StorageProviderConfig = &types.StorageProviderConfig{Provider: "local"}
	dstKB.StorageBackendID = &dstBackendID
	dstKB.StorageProviderConfig = &types.StorageProviderConfig{Provider: "local"}

	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{srcBackendID: srcSvc, dstBackendID: dstSvc},
		providers: map[string]string{srcBackendID: "local", dstBackendID: "local"},
	}
	f.svc.resourceCatalog = catalog
	f.svc.storageResolver = resolver
	f.svc.fileSvc = panicOnDeleteFileService{}
	f.svc.retrieveEngine = parentChildRetrieveRegistry{engine: &partialCloneEngine{vectors: map[string]int{}}}
	f.svc.modelService = parentChildModelService{embedder: parentChildEmbedder{}}

	// Replace default fixture rows with FAQ container + FAQ chunk carrying an image on srcBackendID.
	require.NoError(t, f.db.Where("1 = 1").Delete(&types.Chunk{}).Error)
	require.NoError(t, f.db.Where("1 = 1").Delete(&types.Knowledge{}).Error)

	faqImgBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR-faq-cross-storage")
	srcImgRef, err := srcSvc.SaveBytes(f.ctx, faqImgBytes, 7, "faq.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		f.ctx, srcImgRef, types.ResourceOwnerKnowledge, "faq-src-doc", types.ResourceRelationExtractedImage,
	))

	require.NoError(t, f.db.Create(&types.Knowledge{
		ID:               "faq-src-doc",
		TenantID:         7,
		KnowledgeBaseID:  srcKB.ID,
		Type:             types.KnowledgeTypeFAQ,
		Title:            "FAQ",
		ParseStatus:      types.ParseStatusCompleted,
		EnableStatus:     "enabled",
		EmbeddingModelID: "faq-embed",
	}).Error)

	metaBytes, err := json.Marshal(&types.FAQChunkMetadata{
		StandardQuestion: "如何配置存储？",
		Answers:          []string{"参考图示"},
	})
	require.NoError(t, err)
	require.NoError(t, f.db.Create(&types.Chunk{
		ID:              "faq-chunk-1",
		TenantID:        7,
		KnowledgeID:     "faq-src-doc",
		KnowledgeBaseID: srcKB.ID,
		ChunkType:       types.ChunkTypeFAQ,
		Content:         "参考图示 ![](" + srcImgRef + ")",
		ContentHash:     "faq-hash-1",
		Metadata:        metaBytes,
		ImageInfo:       mustImageInfoJSON(t, []types.ImageInfo{{URL: srcImgRef, OriginalURL: srcImgRef}}),
		Status:          int(types.ChunkStatusIndexed),
		IsEnabled:       true,
	}).Error)

	progress := &types.KBCloneProgress{TaskID: "transfer-task", SourceID: srcKB.ID, TargetID: dstKB.ID}
	err = f.svc.cloneFAQKnowledgeBase(f.ctx, srcKB, dstKB, progress, func(*types.KBCloneProgress, error, string) {})
	require.NoError(t, err)

	dstDocs, err := f.repo.ListKnowledgeByKnowledgeBaseID(f.ctx, 7, dstKB.ID)
	require.NoError(t, err)
	require.Len(t, dstDocs, 1)

	dstChunks, err := f.chunkRepo.ListAllChunksByKnowledgeID(f.ctx, 7, dstDocs[0].ID)
	require.NoError(t, err)
	require.Len(t, dstChunks, 1)

	var imgs []types.ImageInfo
	require.NoError(t, json.Unmarshal([]byte(dstChunks[0].ImageInfo), &imgs))
	require.Len(t, imgs, 1)
	newImgRef := imgs[0].URL
	assert.NotEqual(t, srcImgRef, newImgRef)
	assert.Contains(t, dstChunks[0].Content, newImgRef)
	assert.NotContains(t, dstChunks[0].Content, srcImgRef)

	res, err := catalog.Resolve(f.ctx, newImgRef)
	require.NoError(t, err)
	assert.Equal(t, dstBackendID, res.StorageBackendID)

	require.NoError(t, os.RemoveAll(srcDir))
	rc, err := dstSvc.GetFile(f.ctx, newImgRef)
	require.NoError(t, err)
	gotBytes, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, faqImgBytes, gotBytes)
}

func TestNewPathFileServiceResolverCachesAndBlocksCrossTenant(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	catalog, _ := newResourceCatalogForTest(t)

	backendA := "backend-cache-a"
	backendB := "backend-cache-b"
	svcA := filesvc.NewResourceCatalogFileService(
		filesvc.NewBackendScopedFileService(backendA, filesvc.NewLocalFileService(t.TempDir(), "")), catalog,
	)
	svcB := filesvc.NewResourceCatalogFileService(
		filesvc.NewBackendScopedFileService(backendB, filesvc.NewLocalFileService(t.TempDir(), "")), catalog,
	)
	resolver := &multiBackendResolverStub{
		backends:  map[string]interfaces.FileService{backendA: svcA, backendB: svcB},
		providers: map[string]string{backendA: "local", backendB: "local"},
	}
	f.svc.resourceCatalog = catalog
	f.svc.storageResolver = resolver

	// Save two images on backendB under tenant 7, and one image under foreign tenant 99.
	refB1, err := svcB.SaveBytes(f.ctx, []byte("\x89PNG\r\n\x1a\nb1"), 7, "b1.png", false)
	require.NoError(t, err)
	refB2, err := svcB.SaveBytes(f.ctx, []byte("\x89PNG\r\n\x1a\nb2"), 7, "b2.png", false)
	require.NoError(t, err)
	foreignRef, err := svcB.SaveBytes(f.ctx, []byte("\x89PNG\r\n\x1a\nforeign"), 99, "f.png", false)
	require.NoError(t, err)

	kb := &types.KnowledgeBase{ID: "kb-a", TenantID: 7, StorageBackendID: &backendA}
	pathResolver := f.svc.newPathFileServiceResolver(f.ctx, kb, svcA)

	// Two lookups on backendB should hit storageResolver only ONCE (cached).
	resolved1 := pathResolver(refB1)
	resolved2 := pathResolver(refB2)
	assert.Equal(t, svcB, resolved1)
	assert.Equal(t, svcB, resolved2)
	assert.Len(t, resolver.calls, 1, "expected per-operation cache to resolve backendB once")

	// Cross-tenant resource must be blocked with an unresolved errorFileService.
	blocked := pathResolver(foreignRef)
	isErr, _ := isUnresolvedFileService(blocked)
	assert.True(t, isErr, "cross-tenant resource must be rejected")
}

func TestCloneChunkFailsWhenDestinationBackendUnavailable(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	missingBackend := "backend-disabled"
	f.kbs.values["other"].StorageBackendID = &missingBackend
	f.svc.storageResolver = &multiBackendResolverStub{
		resolveErr: map[string]error{missingBackend: os.ErrPermission},
	}
	dstKnowledge := &types.Knowledge{
		ID:              "dst-doc-fail",
		TenantID:        7,
		KnowledgeBaseID: "other",
		Type:            "file",
		ParseStatus:     types.ParseStatusProcessing,
	}
	require.NoError(t, f.db.Create(dstKnowledge).Error)
	srcKnowledge, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)

	err = f.svc.CloneChunk(f.ctx, srcKnowledge, dstKnowledge)
	require.ErrorIs(t, err, os.ErrPermission)
}

func TestCleanupKnowledgeResourcesPreservesSourceFileMatchingImageInfo(t *testing.T) {
	f := newDocumentWriteFixture(t)
	catalog, _ := newResourceCatalogForTest(t)
	physical := filesvc.NewLocalFileService(t.TempDir(), "")
	f.svc.resourceCatalog = catalog
	f.svc.fileSvc = filesvc.NewResourceCatalogFileService(physical, catalog)

	ref, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("\x89PNG\r\n\x1a\nself-source"), 7, "photo.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(
		f.ctx, ref, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationSourceFile,
	))
	require.NoError(t, catalog.Bind(
		f.ctx, ref, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationExtractedImage,
	))
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("file_path", ref).Error)
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").
		Update("image_info", mustImageInfoJSON(t, []types.ImageInfo{{URL: ref}})).Error)

	row, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.NoError(t, f.svc.cleanupKnowledgeResources(f.ctx, row))

	rc, err := f.svc.fileSvc.GetFile(f.ctx, ref)
	require.NoError(t, err, "cleanupKnowledgeResources must never delete knowledge.FilePath")
	_ = rc.Close()
}

func TestCloneChunkRefusesForeignLegacyImage(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	files := filesvc.NewLocalFileService(t.TempDir(), "")
	f.svc.fileSvc = files
	ref, err := files.SaveBytes(f.ctx, []byte("private"), 99, "image.png", false)
	require.NoError(t, err)
	info := mustImageInfoJSON(t, []types.ImageInfo{{URL: ref, OriginalURL: ref}})
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("image_info", info).Error)
	dst := &types.Knowledge{ID: "copy", TenantID: 7, KnowledgeBaseID: "other"}
	require.NoError(t, f.db.Create(dst).Error)
	src, err := f.repo.GetKnowledgeByID(f.ctx, 7, "doc")
	require.NoError(t, err)
	require.ErrorIs(t, f.svc.CloneChunk(f.ctx, src, dst), access.ErrForbidden)
}

func TestImageEditKeepsStoredFileIdentity(t *testing.T) {
	f := newDocumentWriteFixture(t)
	old := types.ImageInfo{URL: "local://7/exports/figure.png", OriginalURL: "figure.png"}
	info := mustImageInfoJSON(t, []types.ImageInfo{old})
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("image_info", info).Error)
	edit := old
	edit.URL = "local://7/exports/different.png"
	err := f.svc.UpdateImageInfo(f.ctx, "doc", "chunk", mustImageInfoJSON(t, []types.ImageInfo{edit}))
	require.ErrorContains(t, err, "image does not belong")
	var stored types.Chunk
	require.NoError(t, f.db.First(&stored, "id = ?", "chunk").Error)
	require.JSONEq(t, info, stored.ImageInfo)
	require.Error(t, f.svc.UpdateImageInfo(f.ctx, "doc", "chunk", "[null]"))
}

func TestCloneImageSourceRequiresDocumentOwnership(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	catalog, _ := cloneRollbackStorage(t, f)
	img, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("image"), 7, "source.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(f.ctx, img, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationSourceFile))
	require.NoError(t, f.db.Model(&types.Knowledge{}).Where("id = ?", "doc").Update("file_path", img).Error)
	other, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("another image"), 7, "figure.png", false)
	require.NoError(t, err)
	require.NoError(t, catalog.Bind(f.ctx, other, types.ResourceOwnerKnowledge, "other-doc",
		types.ResourceRelationExtractedImage))

	resolve := f.svc.cloneImageSource(f.ctx, f.kbs.values["kb"], "doc")
	requireCloneImageReadable(f.ctx, t, resolve(img), img)
	for _, ref := range []string{other, "local://7/imports/other.file"} {
		_, err = resolve(ref).GetFile(f.ctx, ref)
		require.ErrorIs(t, err, access.ErrForbidden)
	}
	requireCloneImageReadable(f.ctx, t, f.svc.fileSvc, other)
}

func TestImageEditPreservesOtherImagesAndMetadata(t *testing.T) {
	f := newDocumentWriteFixture(t)
	images := []types.ImageInfo{
		{URL: "local://7/exports/one.png", OriginalURL: "one.png", Caption: "first"},
		{URL: "local://7/exports/two.png", OriginalURL: "two.png", StartPos: 8, SHA256: "stored"},
	}
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").
		Update("image_info", mustImageInfoJSON(t, images)).Error)
	edit := images[1]
	edit.Caption, edit.SHA256, edit.StartPos = "second", "client value", 42
	require.NoError(t, f.svc.UpdateImageInfo(f.ctx, "doc", "chunk", mustImageInfoJSON(t, []types.ImageInfo{edit})))

	var parent, child types.Chunk
	require.NoError(t, f.db.First(&parent, "id = ?", "chunk").Error)
	require.NoError(t, f.db.First(&child, "parent_chunk_id = ?", "chunk").Error)
	images[1].Caption = "second"
	require.JSONEq(t, mustImageInfoJSON(t, images), parent.ImageInfo)
	require.JSONEq(t, mustImageInfoJSON(t, images[1:]), child.ImageInfo)
	require.Equal(t, "second", child.Content)
	wrongImage := images[0]
	wrongImage.Caption = "would edit a different image"
	payload := mustImageInfoJSON(t, []types.ImageInfo{wrongImage})
	require.ErrorContains(t, f.svc.UpdateImageInfo(f.ctx, "doc", child.ID, payload), "image does not belong")
	require.NoError(t, f.db.First(&parent, "id = ?", "chunk").Error)
	require.JSONEq(t, mustImageInfoJSON(t, images), parent.ImageInfo)
}

func TestImageEditPreservesEachCopyAndLegacyReference(t *testing.T) {
	const ref = "local://7/exports/photo.png"
	for name, img := range map[string]types.ImageInfo{"stored": {URL: ref}, "original only": {OriginalURL: ref}} {
		t.Run(name, func(t *testing.T) {
			f := newDocumentWriteFixture(t)
			img.Caption, img.OCRText = "old", "lines"
			parent := mustImageInfoJSON(t, []types.ImageInfo{img})
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("image_info", parent).Error)
			kinds := []types.ChunkType{types.ChunkTypeImageCaption, types.ChunkTypeImageOCR, types.ChunkTypeImageVector}
			for i, kind := range kinds {
				img.StartPos, img.SHA256 = i+1, "stored"
				content := img.Caption
				if kind == types.ChunkTypeImageOCR {
					content = img.OCRText
				}
				require.NoError(t, f.db.Create(&types.Chunk{
					ID: string(kind), TenantID: 7, KnowledgeID: "doc", KnowledgeBaseID: "kb",
					ParentChunkID: "chunk", ChunkType: kind, Content: content, IsEnabled: true,
					ImageInfo: mustImageInfoJSON(t, []types.ImageInfo{img}),
				}).Error)
			}
			edit := img
			edit.Caption, edit.SHA256 = "new", "client value"
			payload := mustImageInfoJSON(t, []types.ImageInfo{edit})
			require.NoError(t, f.svc.UpdateImageInfo(f.ctx, "doc", "chunk", payload))
			for i, kind := range kinds {
				var child types.Chunk
				require.NoError(t, f.db.First(&child, "id = ?", string(kind)).Error)
				img.StartPos, img.Caption = i+1, "new"
				require.JSONEq(t, mustImageInfoJSON(t, []types.ImageInfo{img}), child.ImageInfo)
				if kind == types.ChunkTypeImageOCR {
					require.Equal(t, "lines", child.Content)
				} else {
					require.Equal(t, "new", child.Content)
				}
			}
			// An edit can address the caption child itself.
			edit.Caption = ""
			captionID := string(types.ChunkTypeImageCaption)
			payload = mustImageInfoJSON(t, []types.ImageInfo{edit})
			require.NoError(t, f.svc.UpdateImageInfo(f.ctx, "doc", captionID, payload))
			var nested int64
			require.NoError(t, f.db.Model(&types.Chunk{}).Where("parent_chunk_id = ?", captionID).Count(&nested).Error)
			require.Zero(t, nested)
			var vector types.Chunk
			require.NoError(t, f.db.First(&vector, "id = ?", string(types.ChunkTypeImageVector)).Error)
			require.Equal(t, "lines", vector.Content)
		})
	}
}

func TestImageEditPreservesOmittedTextAndUnknownFields(t *testing.T) {
	f := newDocumentWriteFixture(t)
	const before = `[{"url":"local://7/exports/a.png","caption":"old","ocr_text":"lines","source_page":7}]`
	require.NoError(t, f.db.Model(&types.Chunk{}).Where("id = ?", "chunk").Update("image_info", before).Error)
	const edit = `[{"url":"local://7/exports/a.png","caption":"corrected","source_page":99}]`
	require.NoError(t, f.svc.UpdateImageInfo(f.ctx, "doc", "chunk", edit))
	var parent types.Chunk
	require.NoError(t, f.db.First(&parent, "id = ?", "chunk").Error)
	const after = `[{"url":"local://7/exports/a.png","caption":"corrected","ocr_text":"lines","source_page":7}]`
	require.JSONEq(t, after, parent.ImageInfo)
}

func TestCloneImageSourceLegacyOriginalOnly(t *testing.T) {
	f := transferFixture(t, access.KBTransferClone)
	catalog, _ := cloneRollbackStorage(t, f)
	ref, err := f.svc.fileSvc.SaveBytes(f.ctx, []byte("original"), 7, "source.png", false)
	require.NoError(t, err)
	info := mustImageInfoJSON(t, []types.ImageInfo{{OriginalURL: ref}})
	copyImage := func() (string, error) {
		resolver := f.svc.cloneImageSource(f.ctx, f.kbs.values["kb"], "doc")
		mapped, _, err := cloneChunkImageInfo(
			f.ctx, resolver, &countingFileService{}, info, 7, "copy", map[string]string{}, nil)
		return mapped, err
	}
	_, err = copyImage()
	require.ErrorIs(t, err, access.ErrForbidden)
	require.NoError(t, catalog.Bind(
		f.ctx, ref, types.ResourceOwnerKnowledge, "doc", types.ResourceRelationExtractedImage))
	mapped, err := copyImage()
	require.NoError(t, err)
	var got []types.ImageInfo
	require.NoError(t, json.Unmarshal([]byte(mapped), &got))
	require.Len(t, got, 1)
	require.NotEmpty(t, got[0].URL)
	require.Equal(t, got[0].URL, got[0].OriginalURL)
	require.NotEqual(t, ref, got[0].URL)
}
