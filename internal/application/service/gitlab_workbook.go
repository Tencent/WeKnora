package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	pgindex "github.com/Tencent/WeKnora/internal/application/repository/retriever/postgres"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/requirementimpact"
	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var errGitLabWorkbook = errors.New("GitLab 工作簿无效")

const sheetFingerprint = "gitlab_sheet_digest"

// isManagedGitLabWorkbook distinguishes the dedicated ingest path from old
// rows that only carried the selector's label.
func isManagedGitLabWorkbook(k *types.Knowledge) bool {
	return k.Channel == types.ConnectorTypeGitLab && k.GetMetadata()["gitlab_workbook_indexed"] == "1"
}

type workbookSheet struct {
	name, text, digest string
	pictures           []sheetPicture
}

type sheetPicture struct {
	cell    string
	picture excelize.Picture
}

func readRequirementSheets(content []byte) ([]workbookSheet, error) {
	f, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var sheets []workbookSheet
	for _, name := range f.GetSheetList() {
		rows, err := f.GetRows(name)
		if err != nil {
			return nil, err
		}
		merges, err := f.GetMergeCells(name, true)
		if err != nil {
			return nil, err
		}
		comments, err := f.GetComments(name)
		if err != nil {
			return nil, err
		}
		cells, err := f.GetPictureCells(name)
		if err != nil {
			return nil, err
		}
		slices.Sort(cells)
		cells = slices.Compact(cells)
		var text strings.Builder
		for _, row := range rows {
			if len(row) > 0 {
				text.WriteString(strings.Join(row, "\t"))
				text.WriteByte('\n')
			}
		}
		for _, comment := range comments {
			fmt.Fprintf(&text, "\n%s 批注：%s\n", comment.Cell, comment.Text)
		}
		sheet := workbookSheet{name: name, text: text.String()}
		for _, cell := range cells {
			pics, err := f.GetPictures(name, cell)
			if err != nil {
				return nil, err
			}
			for _, pic := range pics {
				sheet.pictures = append(sheet.pictures, sheetPicture{cell, pic})
			}
		}
		payload, err := json.Marshal([]any{rows, merges, comments, sheet.picturesForDigest()})
		if err != nil {
			return nil, err
		}
		sheet.digest = recordDigest(string(payload))
		sheets = append(sheets, sheet)
	}
	return sheets, nil
}

func (s workbookSheet) picturesForDigest() []any {
	var out []any
	for _, p := range s.pictures {
		out = append(out, []any{p.cell, p.picture.Extension, p.picture.Format, recordDigest(string(p.picture.File))})
	}
	return out
}

// ingestGitLabWorkbook runs inside the asynchronous datasource task. Embed only
// changed sheets, then publish metadata, chunks, vectors and row deltas in one
// PostgreSQL transaction. The sync run cannot report success for a queued parse.
func (s *knowledgeService) ingestGitLabWorkbook(ctx context.Context, ds *types.DataSource, item *types.FetchedItem,
	metadata map[string]string, tagIDs []string,
) (bool, error) {
	if s.workbookDB == nil || s.workbookDB.Dialector.Name() != "postgres" {
		return false, fmt.Errorf("%w: 需要 PostgreSQL", errGitLabWorkbook)
	}
	kind := metadata[types.MetaKeyGitLabDocumentType]
	if getFileType(item.FileName) != "xlsx" || len(item.Content) == 0 {
		return false, fmt.Errorf("%w: 需要非空 .xlsx 文件", errGitLabWorkbook)
	}
	var sheets []workbookSheet
	var configs requirementimpact.ConfigWorkbook
	var err error
	contractRevision := ""
	if kind == "config" {
		configs, contractRevision, err = readDeclaredConfigWorkbook(ctx, item.FileName, item.Content)
		for _, cfg := range configs.Sheets {
			sheets = append(sheets, workbookSheet{name: cfg.Snapshot.Table, text: cfg.Description, digest: recordDigest(cfg.Description)})
		}
	} else {
		sheets, err = readRequirementSheets(item.Content)
	}
	if err != nil {
		return false, fmt.Errorf("%w: %v", errGitLabWorkbook, err)
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID)
	if err != nil {
		return false, err
	}
	tenant, ok := types.TenantInfoFromContext(ctx)
	if !ok || tenant.ID != ds.TenantID || kb == nil || kb.TenantID != ds.TenantID {
		return false, fmt.Errorf("invalid workbook indexing scope")
	}
	engines := tenant.GetEffectiveEngines()
	if kb.Type != types.KnowledgeBaseTypeDocument || !kb.IsVectorEnabled() || len(engines) == 0 ||
		(kb.VectorStoreID != nil && *kb.VectorStoreID != "") || slices.ContainsFunc(engines, func(e types.RetrieverEngineParams) bool {
		return e.RetrieverEngineType != types.PostgresRetrieverEngineType
	}) {
		return false, fmt.Errorf("%w: 试点需要文档知识库、向量检索与默认 PostgreSQL 检索驱动", errGitLabWorkbook)
	}
	if err := s.checkStorageEngineConfigured(ctx, kb); err != nil {
		return false, err
	}
	if err := s.validateKnowledgeTagIDs(ctx, ds.TenantID, kb.ID, tagIDs); err != nil {
		return false, err
	}
	folder, name := types.SplitKnowledgeRelativePath(item.FileName)
	if _, ok := secutils.ValidateInput(name); !ok {
		return false, fmt.Errorf("%w: 文件名不合法", errGitLabWorkbook)
	}
	if folder != "" {
		if _, ok := secutils.ValidateInput(folder); !ok {
			return false, fmt.Errorf("%w: 路径不合法", errGitLabWorkbook)
		}
	}
	file, err := bytesToFileHeader(item.Content, name)
	if err != nil {
		return false, err
	}
	hash, err := calculateFileHash(file)
	if err != nil {
		return false, err
	}
	previous, err := s.repo.FindByDataSourceExternalID(ctx, ds.TenantID, kb.ID, ds.ID, item.ExternalID)
	if err != nil {
		return false, err
	}
	enrich := kind == "requirement" && (kb.IsWikiAutoGenerateEnabled() || kb.IsGraphEnabled())
	if previous != nil {
		same := unchangedGitLabWorkbook(previous, hash, kind, kb.EmbeddingModelID, contractRevision)
		if same && (previous.ParseStatus == types.ParseStatusCompleted || previous.ParseStatus == types.ParseStatusFinalizing) {
			return false, types.NewDuplicateFileError(previous)
		}
		if same && previous.ParseStatus == types.ParseStatusProcessing {
			return true, s.enqueueGitLabWorkbookPostProcess(ctx, previous)
		}
		if ds.ConflictStrategy == types.ConflictStrategySkip {
			return false, types.NewDuplicateFileError(previous)
		}
		if isManagedGitLabWorkbook(previous) {
			switch previous.ParseStatus {
			case types.ParseStatusProcessing, types.ParseStatusFinalizing:
				return false, fmt.Errorf("GitLab workbook %s is still running post-processing", previous.ID)
			}
		}
	}
	if enrich && s.task == nil {
		return false, errors.New("GitLab workbook post-process queue is unavailable")
	}

	now := time.Now()
	k := &types.Knowledge{ID: uuid.NewString(), TenantID: ds.TenantID, KnowledgeBaseID: kb.ID, Type: "file", Title: name, Channel: types.ConnectorTypeGitLab,
		FolderPath: folder, FileName: name, FileType: "xlsx", FileHash: hash, FileSize: file.Size, EmbeddingModelID: kb.EmbeddingModelID, CreatedAt: now}
	if previous != nil {
		k.ID = previous.ID
		k.CreatedAt = previous.CreatedAt
	}
	metadata["gitlab_workbook_indexed"] = "1"
	if contractRevision != "" {
		metadata[types.MetaKeyConfigContractRevision] = contractRevision
	}
	if previous != nil {
		k.Metadata = previous.Metadata
	}
	k.Metadata, err = mergeKnowledgeMetadata(k.Metadata, metadata)
	if err != nil {
		return false, err
	}
	var old []*types.Chunk
	if previous != nil {
		old, err = s.chunkRepo.ListAllChunksByKnowledgeID(ctx, k.TenantID, k.ID)
		if err != nil {
			return false, err
		}
	}
	files := s.resolveFileService(ctx, kb)
	var stagedImages, stale []string
	clean := func(refs []string) {
		for _, ref := range refs {
			_ = files.DeleteFile(context.WithoutCancel(ctx), ref)
		}
	}
	published := false
	commitStarted := false
	defer func() {
		if !published && !commitStarted {
			if s.resourceCatalog == nil {
				clean(stagedImages)
			}
		}
	}()
	cfg := buildSplitterConfigFromChunking(kb.ChunkingConfig)
	var fresh []*types.Chunk
	var removed []string
	positions := map[string]int{}
	keep := map[string]bool{}
	pos := 0
	for _, sheet := range sheets {
		fp := recordDigest(strings.Join([]string{sheet.digest, kind, k.EmbeddingModelID, k.Title, fmt.Sprintf("%+v", cfg)}, "\x00"))
		var same []*types.Chunk
		for _, c := range old {
			var data map[string]string
			if c.ChunkType == types.ChunkTypeText && len(c.SourceLocators) == 1 && c.SourceLocators[0].Sheet == sheet.name &&
				json.Unmarshal(c.Metadata, &data) == nil && data[sheetFingerprint] == fp {
				same = append(same, c)
			}
		}
		if len(same) > 0 {
			slices.SortFunc(same, func(a, b *types.Chunk) int { return a.ChunkIndex - b.ChunkIndex })
			for _, c := range same {
				keep[c.ID] = true
				positions[c.ID] = pos
				pos++
			}
			continue
		}
		text := sheet.text
		if strings.TrimSpace(text) == "" && len(sheet.pictures) == 0 {
			continue
		}
		text = "# " + sheet.name + "\n\n" + text
		for _, image := range sheet.pictures {
			ref, err := files.SaveBytes(ctx, image.picture.File, k.TenantID, uuid.NewString()+image.picture.Extension, false)
			if err != nil {
				return false, err
			}
			stagedImages = append(stagedImages, ref)
			text += fmt.Sprintf("\n\n![%s](%s)\n", image.cell, ref)
		}
		raw, _ := json.Marshal(map[string]string{sheetFingerprint: fp})
		for _, c := range chunker.Split(text, cfg) {
			fresh = append(fresh, &types.Chunk{ID: uuid.NewString(), TenantID: k.TenantID, KnowledgeID: k.ID, KnowledgeBaseID: kb.ID,
				Content: c.Content, ContextHeader: c.ContextHeader, ChunkIndex: pos, IsEnabled: true, StartAt: c.Start, EndAt: c.End,
				ChunkType: types.ChunkTypeText, Metadata: raw, CreatedAt: now, UpdatedAt: now,
				SourceLocators: types.SourceLocators{{Type: types.SourceLocatorSheet, Sheet: sheet.name}}})
			pos++
		}
	}
	for _, c := range old {
		if !keep[c.ID] {
			removed = append(removed, c.ID)
		}
	}
	var index []*types.IndexInfo
	vectors := map[string][]float32{}
	if len(fresh) > 0 {
		model, err := s.modelService.GetEmbeddingModel(ctx, k.EmbeddingModelID)
		if err != nil {
			return false, err
		}
		for _, c := range fresh {
			// Original image bytes remain attached to their sheet; only text enters the text embedder.
			content := buildKnowledgeIndexContent(k, c.EmbeddingContent())
			index = append(index, &types.IndexInfo{SourceID: c.ID, SourceType: types.ChunkSourceType, ChunkID: c.ID, KnowledgeID: k.ID, KnowledgeBaseID: kb.ID, Content: content, IsEnabled: true})
		}
		for start := 0; start < len(index); start += 32 {
			window := index[start:min(start+32, len(index))]
			texts := make([]string, len(window))
			for i, info := range window {
				texts[i] = info.Content
			}
			batch, err := model.BatchEmbed(ctx, texts)
			if err != nil {
				return false, err
			}
			if len(batch) != len(window) {
				return false, fmt.Errorf("embedding count mismatch")
			}
			for i, v := range batch {
				if len(v) == 0 || len(v) != model.GetDimensions() {
					return false, fmt.Errorf("embedding dimension mismatch")
				}
				vectors[window[i].SourceID] = v
			}
		}
	}
	k.FilePath, err = files.SaveFile(ctx, file, k.TenantID, k.ID)
	if err != nil {
		return false, err
	}

	bodyCompleted := false
	commitStarted = true
	err = s.workbookDB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		repo := repository.NewKnowledgeRepository(tx)
		if previous != nil {
			var locked types.Knowledge
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND tenant_id = ? AND knowledge_base_id = ?", k.ID, k.TenantID, kb.ID).Take(&locked).Error; err != nil {
				return err
			}
			if locked.FilePath != previous.FilePath || !locked.UpdatedAt.Equal(previous.UpdatedAt) || locked.ParseStatus == types.ParseStatusDeleting {
				return fmt.Errorf("source changed while staging workbook")
			}
			stale = append(stale, previous.FilePath)
		} else {
			// Serialize initial creation against concurrent deliveries of the same datasource.
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", ds.ID+":"+item.ExternalID).Error; err != nil {
				return err
			}
			current, err := repo.FindByDataSourceExternalID(ctx, k.TenantID, kb.ID, ds.ID, item.ExternalID)
			if err != nil {
				return err
			}
			if current != nil {
				return fmt.Errorf("source created concurrently")
			}
		}
		if kind == "config" || (previous != nil && previous.GetMetadata()[types.MetaKeyGitLabDocumentType] == "config") {
			if err := requirementimpact.NewStore(tx).ApplyConfigWorkbook(ctx, k.TenantID, kb.ID, k.ID, configs); err != nil {
				return err
			}
		}
		pg := pgindex.NewPostgresRetrieveEngineRepository(tx)
		if len(removed) > 0 {
			if err := pg.DeleteByChunkIDList(ctx, removed, 0, k.Type); err != nil {
				return err
			}
			if err := tx.Unscoped().Where("tenant_id = ? AND knowledge_id = ? AND id IN ?", k.TenantID, k.ID, removed).Delete(&types.Chunk{}).Error; err != nil {
				return err
			}
		}
		for _, c := range old {
			if position, ok := positions[c.ID]; ok && position != c.ChunkIndex {
				if err := tx.Model(&types.Chunk{}).Where("id = ?", c.ID).UpdateColumn("chunk_index", position).Error; err != nil {
					return err
				}
			}
		}
		if err := repository.NewChunkRepository(tx).CreateChunks(ctx, fresh); err != nil {
			return err
		}
		params := map[string]any{"embedding": vectors}
		for start := 0; start < len(index); start += 200 {
			if err := pg.BatchSave(ctx, index[start:min(start+200, len(index))], params); err != nil {
				return err
			}
		}
		var oldSize int64
		if previous != nil {
			oldSize = previous.StorageSize
		}
		var storage int64
		if err := tx.Raw("SELECT COALESCE(SUM(octet_length(content) + dimension * 6 + 200), 0) FROM embeddings WHERE knowledge_id = ?", k.ID).Scan(&storage).Error; err != nil {
			return err
		}
		if delta := storage - oldSize; delta != 0 {
			result := tx.Exec("UPDATE tenants SET storage_used = GREATEST(storage_used + ?, 0) WHERE id = ? AND (storage_quota <= 0 OR ? <= 0 OR storage_used + ? <= storage_quota)", delta, k.TenantID, delta, delta)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return types.NewStorageQuotaExceededError()
			}
		}
		// The normal post-processor owns completion if this PRD has text to enrich.
		textChunks := 0
		if enrich {
			textChunks = len(fresh) + len(keep)
		}
		finalizeIndexedKnowledgeState(k, storage, textChunks, false, time.Now())
		if previous == nil {
			if err := repo.CreateKnowledge(ctx, k); err != nil {
				return err
			}
		} else {
			if err := repo.UpdateKnowledgeColumns(ctx, k.ID, map[string]any{"title": k.Title, "file_name": k.FileName, "folder_path": k.FolderPath, "file_type": k.FileType, "file_path": k.FilePath, "file_size": k.FileSize, "file_hash": k.FileHash, "metadata": k.Metadata, "embedding_model_id": k.EmbeddingModelID, "updated_at": k.UpdatedAt, "processed_at": k.ProcessedAt, "parse_status": k.ParseStatus, "enable_status": k.EnableStatus, "storage_size": storage, "description": "", "summary_status": k.SummaryStatus, "error_message": ""}); err != nil {
				return err
			}
		}
		if err := repo.SetKnowledgeTags(ctx, k.ID, tagIDs); err != nil {
			return err
		}
		bodyCompleted = true
		return nil
	})
	if err != nil {
		if !bodyCompleted {
			clean([]string{k.FilePath})
			commitStarted = false
		}
		return false, err
	}
	if kind == "config" && len(configs.Issues) > 0 {
		item.Warnings = append(item.Warnings, configIssuesAsSyncErrors(configs.Issues)...)
	}
	published = true
	var images []docparser.StoredImage
	for _, ref := range stagedImages {
		images = append(images, docparser.StoredImage{ServingURL: ref})
	}
	s.bindStoredImages(ctx, k, images)
	clean(stale)
	if k.ParseStatus == types.ParseStatusProcessing {
		return previous != nil, s.enqueueGitLabWorkbookPostProcess(ctx, k)
	}
	return previous != nil, nil
}

// unchangedGitLabWorkbook decides whether a re-delivered workbook can keep its
// indexed chunks and config rows: same bytes, same document type, same
// embedding model and the same export-contract revision.
func unchangedGitLabWorkbook(previous *types.Knowledge, hash, kind, embeddingModelID, contractRevision string) bool {
	return isManagedGitLabWorkbook(previous) && previous.FileHash == hash &&
		previous.GetMetadata()[types.MetaKeyGitLabDocumentType] == kind && previous.EmbeddingModelID == embeddingModelID &&
		previous.GetMetadata()[types.MetaKeyConfigContractRevision] == contractRevision
}

// readDeclaredConfigWorkbook applies the project's export-tool contract when it
// covers the workbook, so WeKnora publishes exactly the sheets and columns the
// client build receives. Workbooks the contract does not declare keep the
// header heuristic; the contract is project data and is not a tenant setting.
func readDeclaredConfigWorkbook(ctx context.Context, fileName string, content []byte) (requirementimpact.ConfigWorkbook, string, error) {
	// The sync run resolves one contract up front (fetched from the project's
	// repository when settings.export_contract is set); fall back to the
	// embedded copy so direct uploads and tests behave the same way.
	contract, ok := requirementimpact.ContractFromContext(ctx)
	if !ok {
		var err error
		contract, err = requirementimpact.DefaultExportContract()
		if err != nil {
			return requirementimpact.ConfigWorkbook{}, "", fmt.Errorf("%w: %v", errGitLabWorkbook, err)
		}
	}
	if decl := contract.Workbook(fileName); len(decl) > 0 {
		wb, err := requirementimpact.ReadConfigWorkbookWithContract(bytes.NewReader(content), decl)
		// Prefer the source revision (repository commit SHA) when the contract
		// came from the project repository: it is what the data source stores to
		// detect a contract change, so per-workbook metadata must match it or
		// every sync would re-ingest.
		if revision, ok := requirementimpact.ContractRevisionFromContext(ctx); ok {
			return wb, revision, err
		}
		return wb, contract.Revision, err
	}
	// Not covered by the contract: heuristic reader, revision "" so the
	// short-circuit compares like with like and never re-ingests on contract bumps.
	wb, err := requirementimpact.ReadConfigWorkbook(bytes.NewReader(content))
	return wb, "", err
}

func configIssuesAsSyncErrors(issues []requirementimpact.ConfigIssue) []types.SyncItemError {
	out := make([]types.SyncItemError, 0, len(issues))
	for _, issue := range issues {
		out = append(out, types.SyncItemError{Title: issue.Sheet, Code: issue.Code, Message: issue.Message})
	}
	return out
}

// Resume the queue handoff from the committed processing row on sync retry.
func (s *knowledgeService) enqueueGitLabWorkbookPostProcess(ctx context.Context, k *types.Knowledge) error {
	if s.task == nil {
		return errors.New("GitLab workbook post-process queue is unavailable")
	}
	return s.enqueueKnowledgePostProcessTask(ctx, k, asynq.TaskID("gitlab-workbook-"+k.ID+"-"+recordDigest(k.FilePath)))
}
