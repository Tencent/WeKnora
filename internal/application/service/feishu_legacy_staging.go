package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/datasource"
	feishucore "github.com/Tencent/WeKnora/internal/datasource/connector/feishu/core"
	"github.com/Tencent/WeKnora/internal/feishusynccontrol"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/officeguard"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
)

func safeLegacyIncrementalEnabled() bool {
	v, e := strconv.ParseBool(os.Getenv("FEISHU_SAFE_INCREMENTAL_ENABLED"))
	return e == nil && v
}

func legacyWikiDrive(kind string) bool {
	return kind == "feishu" || kind == "feishu_drive" || kind == "lark" || kind == "lark_drive"
}

// A signed full traversal may leave unpublished candidates pending. The final
// repository transaction still requires current-run receipts for EVERY public
// document, current authority, and no held/revoked resources before release.
// Keep partial status and failure counts; never certify a failed document.
func fullFeishuReconciliationContext(
	ctx context.Context, ds *types.DataSource, forceFull bool, result *types.SyncResult,
) context.Context {
	if ds == nil || result == nil || !forceFull ||
		!safeLegacyIncrementalEnabled() || !legacyWikiDrive(ds.Type) {
		return ctx
	}
	if (result.Failed != 0 || result.Deferred != 0 || result.Unsupported != 0) &&
		(!types.LegacyReconciliationRead(ctx, ds.ID) ||
			feishusynccontrol.ReconciliationPolicy(ctx, ds.ID) == "") {
		return ctx
	}
	return types.WithLegacyFullReconciliation(ctx)
}

// A completed signed traversal may contain only isolated private refusals.
// Let its final publication transaction prove the entire public inventory;
// that transaction still refuses any missing public receipt or held resource.
func feishuTraversalFailure(
	ctx context.Context,
	ds *types.DataSource,
	full bool,
	result *types.SyncResult,
) error {
	if types.LegacyFullReconciliation(fullFeishuReconciliationContext(ctx, ds, full, result)) {
		return nil
	}
	return allFetchedItemsFailedError(result)
}

func legacyFetchNeedsHold(err error) bool {
	// A known availability fault is not evidence of withdrawn access. An
	// authentication/permission/not-found or unclassified result is uncertain,
	// never a permanent-delete assertion.
	return !errors.Is(err, feishucore.ErrRateLimited) && !errors.Is(err, feishucore.ErrTransient) &&
		!errors.Is(err, utils.ErrSSRFRequestRejected) &&
		!errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled)
}

func legacyItemNeedsHold(item *types.FetchedItem) bool {
	category := item.Metadata["feishu_error_category"]
	return category != "rate_limit" && category != "transient"
}

// Only server-owned sync executions can change persistent source quarantine.
func (s *DataSourceService) legacySourceUncertain(
	ctx context.Context,
	ds *types.DataSource,
	uncertain bool,
) error {
	if !safeLegacyIncrementalEnabled() || !legacyWikiDrive(ds.Type) {
		return nil
	}
	store, err := repository.FeishuLegacyStoreFor(s.knowledgeService.GetRepository())
	if err != nil {
		return err
	}
	return store.SetSourceUncertain(context.WithoutCancel(ctx), ds, uncertain)
}

func (s *DataSourceService) legacyMissingItem(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
) error {
	store, err := repository.FeishuLegacyStoreFor(s.knowledgeService.GetRepository())
	if err != nil {
		return err
	}
	// Listing absence is not a trustworthy permanent-delete event, including
	// when SyncDeletions is false. Preserve the old version privately, deny
	// reads now, but isolate this resource so siblings can continue. Historical
	// unbound content still uses RestrictDocument's source-wide fallback.
	err = store.RestrictDocument(context.WithoutCancel(ctx), ds, item.ExternalID)
	if err != nil {
		return err
	}
	return &datasource.DocumentFailureError{Code: "feishu_document_access_unavailable"}
}

func (s *knowledgeService) restrictLegacyUnverifiedChildren(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
	store *repository.FeishuLegacyStore,
) error {
	children, err := s.repo.FindByMetadataKeyPrefix(
		ctx,
		ds.TenantID,
		ds.KnowledgeBaseID,
		"external_id",
		types.SubtreeChildPrefix(item.ExternalID),
	)
	if err != nil {
		return err
	}
	held := false
	for _, child := range children {
		meta := child.GetMetadata()
		if meta["datasource_id"] != ds.ID {
			continue
		}
		if item.ReplacesSubtree && slices.Contains(item.SubtreeKeep, meta["external_id"]) {
			continue
		}
		if _, err := store.RestrictSource(ctx, ds, meta["external_id"], false); err != nil {
			return err
		}
		held = true
	}
	if held {
		return types.ErrLegacySourceRestricted
	}
	return nil
}

// StageFeishuLegacyItem is synchronous at the cursor boundary, but its private
// database artifacts survive retries/crashes. It does not call ReparseKnowledge
// or dispatch the unsafe stable-KID delete/recreate pipeline.
func (s *knowledgeService) StageFeishuLegacyItem(
	ctx context.Context, ds *types.DataSource, item *types.FetchedItem, tagIDs []string,
) (*types.FeishuLegacyReceipt, error) {
	if repository.SourceStagingRecoveryClaimed(ctx) {
		// This explicit intent binds the current fetch, not a historical failed
		// version. A later v3 observation must reject this v2 candidate rather
		// than silently substituting another snapshot within the same request.
		return s.stageFeishuLegacyItem(ctx, ds, item, tagIDs)
	}
	receipt, err := recoverFeishuSnapshot(ctx, item, func(
		candidate *types.FetchedItem,
	) (*types.FeishuLegacyReceipt, error) {
		return s.stageFeishuLegacyItem(ctx, ds, candidate, tagIDs)
	})
	if item != nil && item.AutoRecovered {
		execution, _ := types.SyncExecutionFromContext(ctx)
		logger.Infof(
			ctx,
			"feishu_auto_recovery cause=latest_source_snapshot_changed outcome=accepted "+
				"datasource_id=%s sync_log_id=%s execution_generation=%d knowledge_id=%s",
			ds.ID,
			execution.SyncLogID,
			execution.Generation,
			receipt.KnowledgeID,
		)
	}
	return receipt, err
}

func (s *knowledgeService) stageFeishuLegacyItem(
	ctx context.Context,
	ds *types.DataSource,
	item *types.FetchedItem,
	tagIDs []string,
) (receipt *types.FeishuLegacyReceipt, err error) {
	defer func() {
		var fence *repository.LegacyFenceError
		if errors.As(err, &fence) {
			// IDs and a stable reason only: no content, URLs, credentials or nonce.
			execution, _ := types.SyncExecutionFromContext(ctx)
			var changed *feishuSnapshotChangedError
			if errors.As(err, &changed) && changed.dimension != "" {
				logger.Warnf(ctx, "feishu_snapshot_mismatch dimension=%s tenant_id=%d datasource_id=%s sync_log_id=%s",
					changed.dimension, ds.TenantID, ds.ID, execution.SyncLogID)
			}
			logger.Warnf(
				ctx,
				"feishu_version_fence reason=%s tenant_id=%d datasource_id=%s "+
					"sync_log_id=%s execution_generation=%d",
				fence.Reason,
				ds.TenantID,
				ds.ID,
				execution.SyncLogID,
				execution.Generation,
			)
		}
	}()
	if !safeLegacyIncrementalEnabled() || !legacyWikiDrive(ds.Type) || len(item.Content) == 0 ||
		item.IsDeleted ||
		item.ExternalID == "" {
		return nil, ErrFeishuStagingRequired
	}
	if datasource.LegacyFeishuSyncSuspended(ds.Type) {
		return nil, datasource.ErrLegacyFeishuSyncSuspended
	}
	if s.config == nil || strings.TrimSpace(os.Getenv("RETRIEVE_DRIVER")) != "postgres" {
		return nil, ErrFeishuStagingRequired
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, ds.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}
	if kb.TenantID != ds.TenantID || kb.Type != types.KnowledgeBaseTypeDocument ||
		kb.VectorStoreID != nil ||
		!kb.NeedsEmbeddingModel() {
		return nil, ErrFeishuStagingRequired
	}
	if err := officeguard.ValidateBytes(ctx, item.Content, item.FileName); err != nil {
		return nil, err
	}
	defer func() {
		if receipt == nil {
			return
		}
		// The identity-only operation committed with publication. Wake only
		// that existing lane; a receipt/cursor retry must never append it again.
		// A failed Redis trigger leaves durable work for the next sync or startup.
		if wakeErr := s.wakeFeishuPublishedWiki(ctx, kb); wakeErr != nil {
			logger.Warnf(ctx, "feishu published Wiki trigger pending kb=%s: %v", kb.ID, wakeErr)
		}
	}()
	store, err := repository.FeishuLegacyStoreFor(s.repo)
	if err != nil {
		return nil, err
	}
	fileSvc, storageID, storageStamp, err := s.legacyCandidateStorage(ctx, kb, store)
	if err != nil {
		if errors.Is(err, ErrFeishuStagingRequired) {
			if denyErr := store.SetSourceUncertain(ctx, ds, true); denyErr != nil {
				return nil, errors.Join(err, denyErr)
			}
		}
		return nil, err
	}
	if err = legacyStagingCapacity(ctx, fileSvc, int64(len(item.Content))); err != nil {
		return nil, err
	}
	// Old attachment rows cannot outlive a now-missing/unverifiable parent
	// dependency. Quarantine, never invoke the old physical subtree sweep.
	if err := s.restrictLegacyUnverifiedChildren(ctx, ds, item, store); err != nil {
		return nil, err
	}
	// Root traversal location is not document content. A move between roots
	// already authorized by this same datasource must not force re-embedding.
	// Datasource configuration and the source-owned identity stay fenced.
	resource, attempt, err := s.beginLegacySourceIdentity(ctx, kb, store, ds, item)
	if err != nil {
		return nil, err
	}
	if attempt.Status == "published" {
		receipt, err = store.Receipt(ctx, resource, attempt)
		if err != nil {
			return nil, err
		}
		return receipt, types.NewDuplicateFileError(&types.Knowledge{ID: resource.KnowledgeID})
	}
	defer func() {
		if err != nil {
			var progress *repository.FeishuEmbeddingProgress
			if errors.As(err, &progress) {
				return
			}
			clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			_ = store.Abandon(clean, attempt)
		}
	}()
	fileType := getFileType(item.FileName)
	if !isValidFileType(item.FileName) {
		return nil, ErrInvalidFileType
	}
	var overrides *types.KnowledgeProcessOverrides
	meta := map[string]string{}
	existing, loadErr := s.repo.GetKnowledgeByID(ctx, ds.TenantID, resource.KnowledgeID)
	if resource.State == "hold" && len(resource.QuarantineSnapshot) > 2 {
		var private struct {
			Knowledge types.Knowledge `json:"knowledge"`
		}
		if e := json.Unmarshal(resource.QuarantineSnapshot, &private); e != nil {
			return nil, e
		}
		if private.Knowledge.ID == resource.KnowledgeID {
			existing = &private.Knowledge
			loadErr = nil
		}
	}
	if loadErr == nil {
		if !s.legacyPreviousFileIsControlled(ctx, kb, existing.FilePath) {
			if denyErr := store.SetSourceUncertain(ctx, ds, true); denyErr != nil {
				return nil, denyErr
			}
			return nil, ErrFeishuStagingRequired
		}
		overrides, err = existing.ProcessOverrides()
		if err != nil {
			return nil, err
		}
		for k, v := range existing.GetMetadata() {
			meta[k] = v
		}
	} else if !errors.Is(loadErr, repository.ErrKnowledgeNotFound) {
		return nil, loadErr
	}
	if requested, claimed := repository.SourceDocumentReparseOverrides(ctx); claimed &&
		requested != nil {
		overrides = requested
		meta["feishu_reparse_process_config"] = "true"
	}
	eff, err := resolveFileImportProcessConfig(ctx, kb, fileType, overrides, nil)
	if err != nil {
		return nil, err
	}
	engine := eff.ChunkingConfig.ResolveParserEngine(fileType)
	parserOverrides := MergeParserEngineOverrides(s.getParserEngineOverridesFromContext(ctx), nil)
	if overrides != nil {
		parserOverrides = MergeParserEngineOverrides(
			parserOverrides,
			overrides.ParserEngineOverrides,
		)
	}
	applyParserRuleOverrides(parserOverrides, eff.ChunkingConfig, fileType)
	if meta["feishu_reparse_process_config"] != "true" {
		if err := applyFeishuDocumentParserOverride(ds, item, engine, parserOverrides); err != nil {
			return nil, err
		}
	}
	if err = validateParserEngineOverrideURLs(parserOverrides); err != nil {
		return nil, err
	}
	reader := s.resolveDocReader(ctx, engine, fileType, false, parserOverrides)
	if reader == nil {
		return nil, errors.New("Feishu candidate parser unavailable")
	}
	if err = store.CheckOwner(ctx, ds, attempt); err != nil {
		return nil, err
	}
	parsed, err := s.readFeishuCandidate(
		ctx,
		reader,
		&types.ReadRequest{
			FileContent:                 item.Content,
			FileName:                    item.FileName,
			FileType:                    fileType,
			Title:                       item.Title,
			ParserEngine:                engine,
			ParserEngineOverrides:       parserOverrides,
			RequestID:                   attempt.ID,
			ParserSemanticChunkMaxChars: types.DefaultParserSemanticChunkMaxChars,
		},
		func(work context.Context) error { return store.Renew(work, ds, attempt) },
	)
	if err != nil {
		if errors.Is(err, docparser.ErrCandidateImageData) {
			return nil, &feishuStagingRefusal{reason: "image_assets_unavailable"}
		}
		return nil, err
	}
	if err := feishuDocumentParserRefusal(parsed, fileType); err != nil {
		return nil, err
	}
	if err := expandLegacyWorkbooks(parsed, fileType); err != nil {
		return nil, &feishuStagingRefusal{reason: "embedded_workbook_unsupported"}
	}
	if parsed.IsAudio {
		return nil, &feishuStagingRefusal{reason: "audio_not_supported"}
	}
	assetFiles := &legacyAssetFiles{
		FileService: fileSvc, tenant: ds.TenantID, attempt: attempt.ID,
		renew: func(check context.Context) error { return store.Renew(check, ds, attempt) },
	}
	images, err := docparser.ResolveCandidateImages(ctx, parsed, assetFiles, ds.TenantID)
	if err != nil {
		if errors.Is(err, docparser.ErrCandidateImageData) {
			return nil, &feishuStagingRefusal{reason: "image_assets_unavailable"}
		}
		return nil, err
	}
	if err = store.CheckpointAssets(ctx, ds, attempt, assetFiles.assets, storageID, storageStamp); err != nil {
		return nil, err
	}
	if strings.TrimSpace(parsed.MarkdownContent) == "" {
		return nil, &feishuStagingRefusal{reason: "empty_parsed_content"}
	}
	sanitizeReadResult(parsed)
	// Reuse the production parser span validation and segment boundaries.
	segments, segmented, err := materializeParserDefinedSegments(
		parsed,
		eff.ChunkingConfig.ParserSemanticChunkMaxChars,
	)
	if err != nil {
		return nil, err
	}
	var parts []types.ParsedChunk
	var parents []types.ParsedParentChunk
	baseConfig := buildSplitterConfigFromChunking(eff.ChunkingConfig)
	baseConfig.EmbeddingPrefix = item.Title + "\n\n"
	parentConfig, childConfig := buildParentChildConfigs(eff.ChunkingConfig, baseConfig)
	if segmented {
		parts, parents, err = splitMaterializedParserSegments(
			segments,
			baseConfig,
			eff.ChunkingConfig.EnableParentChild,
			parentConfig,
			childConfig,
		)
		if err != nil {
			return nil, err
		}
	} else {
		var controlled bool
		parts, controlled, err = materializeParserDefinedChunks(parsed, eff.ChunkingConfig.ParserSemanticChunkMaxChars)
		if err != nil {
			return nil, err
		}
		if !controlled && eff.ChunkingConfig.EnableParentChild {
			pc := chunker.SplitParentChild(parsed.MarkdownContent, parentConfig, childConfig)
			for _, p := range pc.Parents {
				parents = append(parents, types.ParsedParentChunk{
					Content: p.Content, Seq: p.Seq, Start: p.Start, End: p.End,
				})
			}
			for _, p := range pc.Children {
				parts = append(parts, types.ParsedChunk{
					Content:       p.Content,
					ContextHeader: p.ContextHeader,
					Seq:           p.Seq,
					Start:         p.Start,
					End:           p.End,
					ParentIndex:   p.ParentIndex,
				})
			}
		} else if !controlled {
			for _, p := range chunker.Split(parsed.MarkdownContent, baseConfig) {
				parts = append(parts, types.ParsedChunk{
					Content: p.Content, ContextHeader: p.ContextHeader, Seq: p.Seq, Start: p.Start, End: p.End,
				})
			}
		}
	}
	if err := validateParsedEmbeddingBudget(parts, baseConfig); err != nil {
		return nil, &feishuStagingRefusal{reason: "embedding_budget_exceeded"}
	}
	chunkLimit := 10000
	if _, _, ok := repository.LargeSourceReparseRequest(ctx); ok && fileType == "xlsx" {
		chunkLimit = repository.LargeFeishuChunkLimit
	}
	if len(parts) == 0 || len(parts)+len(parents) > chunkLimit {
		logger.Warnf(ctx, "Feishu chunk count refused source=%s external_id=%s text=%d parents=%d limit=%d",
			ds.ID, item.ExternalID, len(parts), len(parents), chunkLimit)
		return nil, &feishuStagingRefusal{reason: "chunk_count_out_of_bounds"}
	}
	chunks := make([]*types.Chunk, len(parts))
	headers := map[string]string{}
	texts := make([]string, len(parts))
	for i, p := range parts {
		chunks[i] = &types.Chunk{
			ID:                     uuid.NewString(),
			TenantID:               ds.TenantID,
			KnowledgeID:            resource.KnowledgeID,
			KnowledgeBaseID:        kb.ID,
			Content:                p.Content,
			ChunkIndex:             i,
			ChunkType:              types.ChunkTypeText,
			IsEnabled:              true,
			IndexStatus:            "ready",
			Status:                 int(types.ChunkStatusIndexed),
			StartAt:                p.Start,
			EndAt:                  p.End,
			Metadata:               mergeParserChunkMetadata(nil, p.Metadata),
			RelationChunks:         types.JSON(`[]`),
			IndirectRelationChunks: types.JSON(`[]`),
		}
		if len(tagIDs) == 1 {
			chunks[i].TagID = tagIDs[0]
		}
		chunks[i].ContextHeader = p.ContextHeader
		chunks[i].SourceLocators = p.SourceLocators
		headers[chunks[i].ID] = p.ContextHeader
		texts[i] = item.Title + "\n\n" + chunks[i].EmbeddingContent()
	}
	// Match ordinary parent-child ingestion: only parent context has
	// adjacency; child retrieval expands its exact parent, not sibling text.
	if len(parents) == 0 {
		for i, c := range chunks {
			if i > 0 {
				c.PreChunkID = chunks[i-1].ID
			}
			if i+1 < len(chunks) {
				c.NextChunkID = chunks[i+1].ID
			}
		}
	}
	// Each candidate owns fresh parent IDs; no lookup can attach children to
	// an old public parent. Only the text slice above is sent for embedding.
	parentChunks := make([]*types.Chunk, len(parents))
	for i, p := range parents {
		parentChunks[i] = &types.Chunk{
			ID:              uuid.NewString(),
			TenantID:        ds.TenantID,
			KnowledgeID:     resource.KnowledgeID,
			KnowledgeBaseID: kb.ID,
			Content:         p.Content,
			ChunkIndex:      p.Seq,
			ChunkType:       types.ChunkTypeParentText,
			IsEnabled:       true,
			StartAt:         p.Start,
			EndAt:           p.End,
			Metadata:        mergeParserChunkMetadata(nil, p.Metadata),
			SourceLocators:  p.SourceLocators,
		}
		if len(tagIDs) == 1 {
			parentChunks[i].TagID = tagIDs[0]
		}
		if i > 0 {
			parentChunks[i].PreChunkID = parentChunks[i-1].ID
			parentChunks[i-1].NextChunkID = parentChunks[i].ID
		}
	}
	if len(parentChunks) > 0 {
		for i, p := range parts {
			if p.ParentIndex >= 0 && p.ParentIndex < len(parentChunks) {
				chunks[i].ParentChunkID = parentChunks[p.ParentIndex].ID
			}
		}
	}
	chunks = append(chunks, parentChunks...)
	vlmStamp := ""
	if eff.EnableMultimodel && len(images) > 0 && eff.VLMConfig.ModelID != "" {
		vlmStamp, err = store.ModelStamp(ctx, eff.VLMConfig.ModelID)
		if err != nil {
			return nil, err
		}
	}
	chunks, err = s.enrichLegacyImages(ctx, ds, kb, eff, store, attempt, assetFiles, images, chunks)
	if err != nil {
		return nil, err
	}
	// The complete graph now includes candidate OCR/caption children. Parent
	// context remains unindexed; image children follow their ordinary semantics.
	texts = nil
	var embeddingInputs []types.FeishuLegacyEmbeddingInput
	for _, c := range chunks {
		if c.ChunkType != types.ChunkTypeParentText {
			text := item.Title + "\n\n" + c.EmbeddingContent()
			texts = append(texts, text)
			embeddingInputs = append(embeddingInputs, types.FeishuLegacyEmbeddingInput{
				ChunkID: c.ID, SHA256: repository.LegacyEmbeddingInputHash(text),
			})
		}
	}
	stamp, err := store.ModelStamp(ctx, kb.EmbeddingModelID)
	if err != nil {
		return nil, err
	}
	model, err := s.modelService.GetEmbeddingModelForTenant(ctx, kb.EmbeddingModelID, ds.TenantID)
	if err != nil {
		return nil, err
	}
	if err = store.CheckOwner(ctx, ds, attempt); err != nil {
		return nil, err
	}
	// Historical generic model rows have no gateway limit. Bound this direct
	// path as well; a configured model limit can split these batches further.
	leaseModel := &legacyLeaseEmbedder{Embedder: model, renew: func(check context.Context) error {
		return store.Renew(check, ds, attempt)
	}, progress: func(check context.Context, completed int) {
		logger.Infof(
			check,
			"Feishu candidate embedding progress source=%s attempt=%s completed=%d total=%d",
			ds.ID,
			attempt.ID,
			completed,
			len(texts),
		)
	}}
	checkpoint := types.FeishuLegacyEmbeddingCheckpoint{
		ModelID: kb.EmbeddingModelID, ModelStamp: stamp,
		KBConfigSHA256: repository.LegacyKBConfigHash(kb), Dimension: model.GetDimensions(),
		Inputs: embeddingInputs,
	}
	if len(embeddingInputs) > 10000 {
		requestID, configHash, ok := repository.LargeSourceReparseRequest(ctx)
		if !ok || len(chunks) > repository.LargeFeishuChunkLimit ||
			int64(len(embeddingInputs))*int64(model.GetDimensions())*4 > 512<<20 {
			logger.Warnf(ctx, "Feishu embedding input count refused source=%s external_id=%s inputs=%d",
				ds.ID, item.ExternalID, len(embeddingInputs))
			return nil, &feishuStagingRefusal{reason: "chunk_count_out_of_bounds"}
		}
		checkpoint.Version, checkpoint.RequestID, checkpoint.SourceConfig = 2, requestID, configHash
	}
	vectors, err := embedLegacyCheckpointed(ctx, store, ds, attempt, leaseModel,
		checkpoint, texts)
	if err != nil {
		return nil, annotateSourceEmbeddingFailure(err)
	}
	form, file, err := feishuFile(item.Content, item.FileName)
	if err != nil {
		return nil, err
	}
	defer form.RemoveAll()
	// Candidate path is disjoint even when logical KID/filename are identical.
	path, err := fileSvc.SaveFile(ctx, file, ds.TenantID, attempt.ID)
	if err != nil {
		return nil, err
	}
	md5hash, err := calculateFileHash(file)
	if err != nil {
		return nil, err
	}
	for k, v := range item.Metadata {
		meta[k] = v
	}
	meta["datasource_id"] = ds.ID
	meta["external_id"] = item.ExternalID
	meta["source_resource_id"] = item.SourceResourceID
	meta["source_updated_at"] = item.UpdatedAt.UTC().Format(time.RFC3339Nano)
	meta["feishu_legacy_attempt"] = attempt.ID
	b, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	k := types.Knowledge{
		ID:               resource.KnowledgeID,
		TenantID:         ds.TenantID,
		KnowledgeBaseID:  kb.ID,
		Type:             "file",
		Title:            item.Title,
		Source:           item.URL,
		Channel:          ds.Type,
		FileName:         item.FileName,
		FileType:         fileType,
		FileSize:         int64(len(item.Content)),
		FileHash:         md5hash,
		FilePath:         path,
		EmbeddingModelID: kb.EmbeddingModelID,
		Metadata:         types.JSON(b),
	}
	if meta["feishu_reparse_process_config"] == "true" {
		if err := k.SetProcessOverrides(overrides); err != nil {
			return nil, err
		}
	}
	m := types.FeishuLegacyManifest{
		Knowledge:        k,
		Chunks:           chunks,
		ChunkHeaders:     headers,
		EmbeddingModelID: kb.EmbeddingModelID,
		KBConfigSHA256:   repository.LegacyKBConfigHash(kb),
		ModelStamp:       stamp,
		Dimension:        model.GetDimensions(),
	}
	m.StorageBackendID = storageID
	m.StorageStamp = storageStamp
	m.Assets = assetFiles.assets
	if vlmStamp != "" {
		m.VLMModelID = eff.VLMConfig.ModelID
		m.VLMModelStamp = vlmStamp
	}
	for _, asset := range m.Assets {
		if err = assetFiles.verify(ctx, asset.Path, asset.SHA256, asset.Bytes); err != nil {
			return nil, err
		}
	}
	if err = store.Prepare(ctx, ds, attempt, m, vectors); err != nil {
		return nil, err
	}
	if err = legacyStagingCapacity(ctx, fileSvc, int64(len(item.Content))); err != nil {
		return nil, err
	}
	var initial types.FeishuLegacyManifest
	if err = json.Unmarshal(attempt.Manifest, &initial); err != nil {
		return nil, err
	}
	if initial.LatestSnapshot != nil || repository.SourceStagingRecoveryClaimed(ctx) {
		if checkErr := verifyFinalFeishuSnapshot(ctx, item); checkErr != nil {
			return nil, checkErr
		}
	}
	if _, err = store.Publish(ctx, ds, attempt); err != nil {
		return nil, err
	}
	// Only a durable, re-read, currently active receipt admits the Sync Cursor.
	return store.Receipt(ctx, resource, attempt)
}

func (s *knowledgeService) wakeFeishuPublishedWiki(
	ctx context.Context,
	kb *types.KnowledgeBase,
) error {
	if !kb.IsWikiEnabled() || s.taskPendingRepo == nil {
		return nil
	}
	pending, err := s.taskPendingRepo.PendingCount(
		ctx,
		types.TypeWikiIngest,
		types.TaskScopeKnowledgeBase,
		kb.ID,
	)
	if err != nil || pending == 0 {
		return err
	}
	return enqueueWikiIngestTrigger(ctx, s.task, kb.TenantID, kb.ID)
}
