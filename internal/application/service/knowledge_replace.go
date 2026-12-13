package service

import (
	"context"
	"encoding/json"
	"mime/multipart"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	secutils "github.com/Tencent/WeKnora/internal/utils"
)

// ReplaceKnowledgeFile swaps the source file of an existing file knowledge in
// place. The knowledge ID, and everything keyed on it (tags, references, data
// source metadata), is preserved while the stored file, hash, size, name and
// metadata are replaced and the document is re-parsed via ReparseKnowledge.
//
// Object storage is not transactional, so the steps are ordered to keep the
// row pointing at a file that exists:
//  1. save the new file under a fresh storage path;
//  2. check the parser before retiring anything;
//  3. install the source, retire chunks and allocate the new attempt atomically;
//  4. remove retired index entries and enqueue parsing;
//  5. only after that succeeds, delete the old file.
//
// If step 3 fails the new file is discarded, unless a re-read shows the write
// committed despite the error — in that case reparse continues so the row is
// not left completed against a new file. If step 4 fails the previous source
// columns are restored (marked failed, since cleanup may already have removed
// the old index) and the new file is discarded. A file is never deleted while
// the row may still reference it.
//
// Identical content under the same name and folder is not re-parsed: changed
// metadata is persisted and a DuplicateKnowledgeError carrying this knowledge
// is returned. Unlike CreateKnowledgeFromFile, this does not treat another
// knowledge's hash as a duplicate — path identity is what connectors need.
func (s *knowledgeService) ReplaceKnowledgeFile(ctx context.Context,
	knowledgeID string, file *multipart.FileHeader, customFileName string, metadata map[string]string,
) (*types.Knowledge, error) {
	if file == nil {
		return nil, werrors.NewBadRequestError("file is required")
	}
	existing, kb, err := loadKnowledgeWrite(ctx, s.repo, s.kbService, knowledgeID)
	if err != nil {
		return nil, err
	}
	if kb != nil && kb.Type == types.KnowledgeBaseTypeFAQ {
		return nil, werrors.NewBadRequestError("FAQ 知识库不支持文件上传，请使用 FAQ 导入功能")
	}
	if existing.Type != "file" || existing.FilePath == "" {
		return nil, werrors.NewBadRequestError("only file knowledge can have its file replaced")
	}
	if existing.ParseStatus == types.ParseStatusDeleting {
		return nil, werrors.NewBadRequestError("knowledge is being deleted")
	}
	if err := s.checkStorageEngineConfigured(ctx, kb); err != nil {
		return nil, err
	}

	fileName, folderPath := file.Filename, existing.FolderPath
	if customFileName != "" {
		customFolder, customName := types.SplitKnowledgeRelativePath(customFileName)
		if customName == "" {
			customName = file.Filename
		}
		fileName = customName
		// A path-qualified name relocates the knowledge. A bare filename
		// keeps the existing folder so callers can pass file.Filename as
		// customFileName without moving the document to the KB root.
		if knowledgeCustomNameRelocates(customFileName) {
			folderPath = customFolder
		}
	}
	safeFileName, ok := secutils.ValidateInput(fileName)
	if !ok {
		return nil, werrors.NewValidationError("文件名包含非法字符")
	}
	if folderPath != "" {
		safeFolderPath, ok := secutils.ValidateInput(folderPath)
		if !ok {
			return nil, werrors.NewValidationError("文件夹路径包含非法字符")
		}
		folderPath = types.NormalizeKnowledgeFolderPath(safeFolderPath)
	}
	fileType := getFileType(safeFileName)

	// ReparseKnowledge reuses the stored overrides as-is, so check them against
	// the new file type here.
	overrides, err := existing.ProcessOverrides()
	if err != nil {
		return nil, err
	}
	if _, err := resolveFileImportProcessConfig(ctx, kb, fileType, overrides, nil); err != nil {
		return nil, err
	}

	if err := ValidateJSONUploadContent(safeFileName, file); err != nil {
		logger.Errorf(ctx, "Invalid JSON replacement content for knowledge %s: %v", existing.ID, err)
		return nil, err
	}

	hash, err := calculateFileHash(file)
	if err != nil {
		return nil, err
	}
	newMetadata, err := mergeKnowledgeMetadata(existing.Metadata, metadata)
	if err != nil {
		return nil, err
	}

	if hash == existing.FileHash && safeFileName == existing.FileName && folderPath == existing.FolderPath {
		current := existing.GetMetadata()
		for k, v := range metadata {
			if current[k] != v {
				if err := s.repo.UpdateKnowledgeColumn(ctx, existing.ID, "metadata", newMetadata); err != nil {
					return nil, err
				}
				existing.Metadata = newMetadata
				break
			}
		}
		return existing, types.NewDuplicateFileError(existing)
	}

	fileSvc := s.resolveFileService(ctx, kb)
	newPath, err := fileSvc.SaveFile(ctx, file, existing.TenantID, existing.ID)
	if err != nil {
		logger.Errorf(ctx, "Failed to save replacement file for knowledge %s: %v", existing.ID, err)
		return nil, err
	}
	// Compensations must still run if the caller's context is cancelled
	// mid-replacement (e.g. a sync task hitting its timeout).
	cleanupCtx := context.WithoutCancel(ctx)

	title := existing.Title
	if title == existing.FileName {
		title = safeFileName
	}
	previousMetadata := existing.Metadata
	if len(previousMetadata) == 0 {
		previousMetadata = types.JSON("{}") // metadata is NOT NULL; an empty JSON writes NULL
	}

	store, versioned := s.repo.(repository.KnowledgeIndexStore)
	if versioned {
		candidate := *existing
		candidate.FilePath, candidate.FileName, candidate.FileType = newPath, safeFileName, fileType
		candidate.Metadata = newMetadata
		if err := s.preflightReparseEngine(ctx, &candidate, ResolveProcessConfig(kb, overrides)); err != nil {
			s.discardReplacementFile(cleanupCtx, fileSvc, existing.TenantID, existing.ID, newPath)
			return nil, err
		}
	} else {
		s.dequeueKnowledgeTasks(cleanupCtx, existing.ID)
	}

	sourceColumns := map[string]interface{}{
		"title":         title,
		"file_name":     safeFileName,
		"folder_path":   folderPath,
		"file_type":     fileType,
		"file_size":     file.Size,
		"file_hash":     hash,
		"file_path":     newPath,
		"metadata":      newMetadata,
		"parse_status":  types.ParseStatusPending,
		"enable_status": "disabled",
		"error_message": "",
		"updated_at":    time.Now(),
	}
	var retired repository.FileRetirement
	var attempt int
	if versioned {
		root := newParseRoot(existing.ID, "")
		sourceColumns["embedding_model_id"] = kb.EmbeddingModelID
		retired, err = store.InstallFileSource(ctx, existing, root, sourceColumns)
		attempt = root.Attempt
	} else {
		err = s.repo.UpdateKnowledgeColumns(ctx, existing.ID, sourceColumns)
	}
	if err != nil {
		current, readErr := s.repo.GetKnowledgeByID(cleanupCtx, existing.TenantID, existing.ID)
		if readErr != nil || current == nil || current.FilePath != newPath || (versioned && !retired.Applied) {
			logger.Errorf(ctx, "Failed to point knowledge %s at its replacement file: %v", existing.ID, err)
			// An ambiguous COMMIT may already have made this file a newer
			// replacement's rollback target.
			if !retired.Applied {
				s.discardReplacementFile(cleanupCtx, fileSvc, existing.TenantID, existing.ID, newPath)
			}
			return nil, err
		}
		logger.Warnf(ctx, "Source update for knowledge %s reported an error after committing; continuing reparse: %v",
			existing.ID, err)
	}

	if versioned {
		ctx = withAttempt(ctx, attempt)
		s.cleanupRetiredFile(ctx, existing, kb, newPath, retired)
	}
	restore := func(values map[string]any) error {
		if versioned {
			return store.RestoreFileSource(cleanupCtx, existing, newPath, attempt, values)
		}
		return s.repo.UpdateKnowledgeColumns(cleanupCtx, existing.ID, values)
	}
	reparsed, err := s.reparseKnowledge(ctx, existing.ID, nil, newPath)
	if err != nil {
		logger.Errorf(ctx, "Reparse after replacing the file of knowledge %s failed, restoring source: %v",
			existing.ID, err)
		if rerr := restore(map[string]interface{}{
			"title":              existing.Title,
			"file_name":          existing.FileName,
			"folder_path":        existing.FolderPath,
			"file_type":          existing.FileType,
			"file_size":          existing.FileSize,
			"file_hash":          existing.FileHash,
			"file_path":          existing.FilePath,
			"embedding_model_id": existing.EmbeddingModelID,
			"metadata":           previousMetadata,
			"parse_status":       types.ParseStatusFailed,
			"error_message":      "File replacement failed; reparse to rebuild the index",
			"updated_at":         time.Now(),
		}); rerr != nil {
			// A newer replacement owns this file now and may still roll back
			// to it. Only the owner may discard its installed source.
			logger.Errorf(ctx, "Failed to restore the source of knowledge %s: %v", existing.ID, rerr)
		} else {
			s.discardReplacementFile(cleanupCtx, fileSvc, existing.TenantID, existing.ID, newPath)
		}
		return nil, err
	}

	if existing.FilePath != newPath && existing.FilePath != "" {
		oldFileSvc := s.resolveFileServiceForPath(cleanupCtx, kb, existing.FilePath)
		if bad, err := isUnresolvedFileService(oldFileSvc); bad {
			logger.Warnf(ctx, "Failed to resolve backend for replaced file %s of knowledge %s: %v",
				existing.FilePath, existing.ID, err)
		} else if knowledgeResourceOwners(s.resourceCatalog, existing.ID).deletable(cleanupCtx, existing.FilePath) {
			if err := oldFileSvc.DeleteFile(cleanupCtx, existing.FilePath); err != nil {
				logger.Warnf(ctx, "Failed to delete replaced file %s of knowledge %s: %v",
					existing.FilePath, existing.ID, err)
			}
		}
	}
	recordKBActivity(ctx, s.audit, existing.TenantID, existing.KnowledgeBaseID, types.AuditActionKnowledgeUpdated,
		"knowledge", existing.ID, types.AuditOutcomeAccepted, map[string]any{
			"title": title, "source_type": "file", "file_type": fileType,
			"processing_status": "pending", "trigger": kbActivityTrigger(ctx),
		})
	return reparsed, nil
}

// The database has already retired these IDs and charged the storage delta.
// A slow external store must never cause a second deletion by knowledge ID.
func (s *knowledgeService) cleanupRetiredFile(
	ctx context.Context, old *types.Knowledge, kb *types.KnowledgeBase, path string, retired repository.FileRetirement,
) {
	if len(retired.ChunkIDs) > 0 && old.EmbeddingModelID != "" {
		model, err := s.modelService.GetEmbeddingModel(ctx, old.EmbeddingModelID)
		if err == nil {
			var engine *retriever.CompositeRetrieveEngine
			engine, err = retriever.CreateRetrieveEngineForKB(
				ctx, s.retrieveEngine, s.ownership, old.TenantID, kb.VectorStoreID)
			if err == nil {
				removeParseIndexes(ctx, engine, retired.ChunkIDs, model.GetDimensions(), kb.Type)
			}
		}
		if err != nil {
			logger.Warnf(ctx, "Resolve retired file index for %s: %v", old.ID, err)
		}
	}
	// Graph and resource bindings use the document namespace, so skip their
	// best-effort cleanup if another replacement has already taken ownership.
	current, err := s.repo.GetKnowledgeByID(ctx, old.TenantID, old.ID)
	if err != nil || current == nil || current.FilePath != path || current.ParseStatus != types.ParseStatusPending ||
		s.currentAttemptSuperseded(ctx, old.ID) {
		return
	}
	urls := slices.DeleteFunc(collectImageURLs(ctx, retired.ImageInfo), func(url string) bool {
		return url == path || url == old.FilePath
	})
	if len(urls) > 0 {
		deleteExtractedImagesWithResolver(ctx, s.newPathFileServiceResolver(ctx, kb, s.resolveFileService(ctx, kb)),
			knowledgeResourceOwners(s.resourceCatalog, old.ID), urls)
	}
	s.retireParseGraph(ctx, current)
}

func knowledgeCustomNameRelocates(customFileName string) bool {
	return strings.Contains(strings.ReplaceAll(customFileName, "\\", "/"), "/")
}

// discardReplacementFile deletes a replacement file that did not become the
// knowledge's source. It re-reads the row first: a write reported as failed
// may still have committed, and a knowledge pointing at a deleted file is
// worse than an orphaned blob, so the file is kept whenever the row still
// (or possibly) references it.
func (s *knowledgeService) discardReplacementFile(ctx context.Context, fileSvc interfaces.FileService,
	tenantID uint64, knowledgeID, filePath string,
) {
	current, err := s.repo.GetKnowledgeByID(ctx, tenantID, knowledgeID)
	if err != nil || (current != nil && current.FilePath == filePath) {
		logger.Warnf(ctx, "Keeping replacement file %s: knowledge %s may still reference it (lookup error: %v)",
			filePath, knowledgeID, err)
		return
	}
	if err := fileSvc.DeleteFile(ctx, filePath); err != nil {
		logger.Warnf(ctx, "Failed to delete discarded replacement file %s: %v", filePath, err)
	}
}

// mergeKnowledgeMetadata overlays updates on the stored metadata object, so
// entries the caller does not manage (e.g. process overrides) survive.
func mergeKnowledgeMetadata(current types.JSON, updates map[string]string) (types.JSON, error) {
	merged, err := current.Map()
	if err != nil {
		return nil, err
	}
	if merged == nil { // stored JSON null
		merged = map[string]interface{}{}
	}
	for k, v := range updates {
		merged[k] = v
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return nil, err
	}
	return types.JSON(b), nil
}
