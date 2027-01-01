package service

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/tracing/langfuse"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

func imagesForMultimodal(images []docparser.StoredImage) []docparser.StoredImage {
	selected := make([]docparser.StoredImage, 0, len(images))
	for _, image := range images {
		if !image.SkipMultimodal {
			selected = append(selected, image)
		}
	}
	return selected
}

func cleanupUnboundInlineImages(
	ctx context.Context, fileSvc interfaces.FileService, images []docparser.StoredImage,
) {
	if fileSvc == nil {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	deleted := make(map[string]struct{})
	for _, image := range images {
		if (!image.Inline && !image.NewlyStored) || image.ServingURL == "" {
			continue
		}
		if _, exists := deleted[image.ServingURL]; exists {
			continue
		}
		deleted[image.ServingURL] = struct{}{}
		if err := fileSvc.DeleteFile(cleanupCtx, image.ServingURL); err != nil {
			logger.Warnf(ctx, "Failed to clean up unbound inline image %s: %v", image.ServingURL, err)
		}
	}
}

// Omitted text is unchanged. Only an explicit empty string clears it.
type imageTextEdit struct {
	URL         string  `json:"url"`
	OriginalURL string  `json:"original_url"`
	Caption     *string `json:"caption"`
	OCRText     *string `json:"ocr_text"`
}

// Each copy can have its own positions, hash and parser metadata. Patch only
// text on exact, persisted references. Return one saved image for new children.
func (edit *imageTextEdit) apply(chunk *types.Chunk) string {
	if chunk.ImageInfo == "" || (edit.URL == "" && edit.OriginalURL == "") {
		return ""
	}
	var images []json.RawMessage
	if json.Unmarshal([]byte(chunk.ImageInfo), &images) != nil ||
		(types.IsImageChildChunkType(chunk.ChunkType) && len(images) != 1) {
		return ""
	}
	var matched json.RawMessage
	changed := false
	for i, raw := range images {
		var saved types.ImageInfo
		if json.Unmarshal(raw, &saved) != nil || saved.URL != edit.URL || saved.OriginalURL != edit.OriginalURL {
			continue
		}
		if (edit.Caption != nil && saved.Caption != *edit.Caption) ||
			(edit.OCRText != nil && saved.OCRText != *edit.OCRText) {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) != nil {
				continue
			}
			if edit.Caption != nil {
				saved.Caption = *edit.Caption
				fields["caption"], _ = json.Marshal(saved.Caption)
			}
			if edit.OCRText != nil {
				saved.OCRText = *edit.OCRText
				fields["ocr_text"], _ = json.Marshal(saved.OCRText)
			}
			images[i], _ = json.Marshal(fields)
			changed = true
		}
		switch chunk.ChunkType {
		case types.ChunkTypeImageCaption:
			if edit.Caption != nil {
				chunk.Content = saved.Caption
			}
		case types.ChunkTypeImageOCR:
			if edit.OCRText != nil {
				chunk.Content = saved.OCRText
			}
		case types.ChunkTypeImageVector:
			// Match the display fallback used by syncEditedImageCopies.
			chunk.Content = saved.Caption
			if chunk.Content == "" {
				chunk.Content = saved.OCRText
			}
		}
		if matched == nil {
			matched = images[i]
		}
	}
	if changed {
		payload, _ := json.Marshal(images)
		chunk.ImageInfo = string(payload)
	}
	if matched == nil {
		return ""
	}
	return "[" + string(matched) + "]"
}

func (s *knowledgeService) UpdateImageInfo(
	ctx context.Context,
	knowledgeID string,
	chunkID string,
	imageInfo string,
) error {
	knowledge, _, err := loadKnowledgeWrite(ctx, s.repo, s.kbService, knowledgeID)
	if err != nil {
		return err
	}
	imageInfo = common.CleanInvalidUTF8(imageInfo)
	var images []*imageTextEdit
	if err := json.Unmarshal([]byte(imageInfo), &images); err != nil {
		return werrors.NewBadRequestError("invalid image information")
	}
	if len(images) != 1 || images[0] == nil {
		return werrors.NewBadRequestError("expected exactly one image")
	}
	image := images[0]

	// Retrieve all chunks with the given parent chunk ID
	chunk, err := s.chunkService.GetChunkByID(ctx, chunkID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get chunk: %v", err)
		return err
	}
	if chunk == nil || chunk.ID != chunkID || chunk.KnowledgeID != knowledge.ID ||
		chunk.TenantID != knowledge.TenantID ||
		chunk.KnowledgeBaseID != knowledge.KnowledgeBaseID {
		return werrors.NewForbiddenError("chunk does not belong to its knowledge document")
	}
	// Editing an image child updates its siblings under the source chunk.
	// It must never create another level of OCR or caption children.
	if types.IsImageChildChunkType(chunk.ChunkType) && chunk.ParentChunkID != "" {
		parent, err := s.chunkService.GetChunkByID(ctx, chunk.ParentChunkID)
		if err != nil {
			return err
		}
		if !sameChunkDocument(chunk, parent) || parent.ID != chunk.ParentChunkID {
			return werrors.NewForbiddenError("image parent does not belong to its document")
		}
		chunk = parent
	}
	tenantID := ctx.Value(types.TenantIDContextKey).(uint64)
	chunkChildren, err := s.chunkService.ListChunkByParentID(ctx, tenantID, chunk.ID)
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"parent_chunk_id": chunk.ID,
			"tenant_id":       tenantID,
		})
		return err
	}
	// Some parsers store images on the parent, others only on individual children.
	var updateChunk, addChunk []*types.Chunk
	imageInfo = ""
	matchedTarget := chunk.ID == chunkID
	hasOCRChunk, hasCaptionChunk := false, false
	for _, row := range append([]*types.Chunk{chunk}, chunkChildren...) {
		if !sameChunkDocument(chunk, row) {
			return werrors.NewForbiddenError("image child does not belong to its document")
		}
		if row != chunk && !types.IsImageChildChunkType(row.ChunkType) {
			continue
		}
		previous, content := row.ImageInfo, row.Content
		saved := image.apply(row)
		if saved == "" {
			continue
		}
		matchedTarget = matchedTarget || row.ID == chunkID
		if imageInfo == "" {
			imageInfo = saved
		}
		hasCaptionChunk = hasCaptionChunk || row.ChunkType == types.ChunkTypeImageCaption
		hasOCRChunk = hasOCRChunk || row.ChunkType == types.ChunkTypeImageOCR
		if row.Content != content || row.ImageInfo != previous {
			updateChunk = append(updateChunk, row)
		}
	}
	if imageInfo == "" || !matchedTarget {
		return werrors.NewForbiddenError("image does not belong to this chunk")
	}

	// Create a new caption chunk if it doesn't exist and we have caption data
	if !hasCaptionChunk && image.Caption != nil && *image.Caption != "" {
		captionChunk := &types.Chunk{
			ID:              uuid.New().String(),
			TenantID:        tenantID,
			KnowledgeID:     chunk.KnowledgeID,
			KnowledgeBaseID: chunk.KnowledgeBaseID,
			Content:         *image.Caption,
			ChunkType:       types.ChunkTypeImageCaption,
			ParentChunkID:   chunk.ID,
			ImageInfo:       imageInfo,
			// CreateChunks inserts with Select("*"), so the gorm default:true never
			// applies -- an unset IsEnabled lands in the database as false and the
			// chunk is silently excluded from retrieval and model context.
			IsEnabled: true,
		}
		addChunk = append(addChunk, captionChunk)
		logger.Infof(ctx, "Created new caption chunk ID: %s for image URL: %s", captionChunk.ID, image.OriginalURL)
	}

	// Create a new OCR chunk if it doesn't exist and we have OCR data
	if !hasOCRChunk && image.OCRText != nil && *image.OCRText != "" {
		ocrChunk := &types.Chunk{
			ID:              uuid.New().String(),
			TenantID:        tenantID,
			KnowledgeID:     chunk.KnowledgeID,
			KnowledgeBaseID: chunk.KnowledgeBaseID,
			Content:         *image.OCRText,
			ChunkType:       types.ChunkTypeImageOCR,
			ParentChunkID:   chunk.ID,
			ImageInfo:       imageInfo,
			IsEnabled:       true,
		}
		addChunk = append(addChunk, ocrChunk)
		logger.Infof(ctx, "Created new OCR chunk ID: %s for image URL: %s", ocrChunk.ID, image.OriginalURL)
	}
	if len(updateChunk) == 0 && len(addChunk) == 0 {
		return nil
	}
	logger.Infof(ctx, "Updated %d chunks out of %d total chunks", len(updateChunk), len(chunkChildren)+1)

	if len(addChunk) > 0 {
		err := s.chunkRepo.CreateChunks(ctx, addChunk)
		if err != nil {
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"add_chunk_size": len(addChunk),
			})
			return err
		}
	}

	// Update the chunks
	for _, c := range updateChunk {
		err := s.chunkRepo.UpdateChunk(ctx, c)
		if err != nil {
			logger.ErrorWithFields(ctx, err, map[string]interface{}{
				"chunk_id":     c.ID,
				"knowledge_id": c.KnowledgeID,
			})
			return err
		}
	}

	// Update the chunk vector
	err = s.updateChunkVector(ctx, chunk.KnowledgeBaseID, append(updateChunk, addChunk...))
	if err != nil {
		logger.ErrorWithFields(ctx, err, map[string]interface{}{
			"chunk_id":     chunk.ID,
			"knowledge_id": chunk.KnowledgeID,
		})
		return err
	}

	// Caption and OCR edits leave the uploaded source bytes unchanged.
	// Reparse checks those bytes against the original upload digest.
	if knowledge.Type == "file" {
		return nil
	}
	// Update the knowledge file hash
	knowledge, err = s.repo.GetKnowledgeByID(ctx, tenantID, knowledgeID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get knowledge: %v", err)
		return err
	}
	fileHash := calculateStr(knowledgeID, knowledge.FileHash, imageInfo)
	knowledge.FileHash = fileHash
	err = s.repo.UpdateKnowledge(ctx, knowledge)
	if err != nil {
		logger.Warnf(ctx, "Failed to update knowledge file hash: %v", err)
	}

	logger.Infof(ctx, "Updated chunk successfully, chunk ID: %s, knowledge ID: %s", chunk.ID, chunk.KnowledgeID)
	return nil
}

// enqueueImageMultimodalTasks enqueues asynq tasks for multimodal image
// processing. It returns an error only when no path is left to move the
// knowledge out of "processing" (see releaseUnownedMultimodalSlots).
func (s *knowledgeService) enqueueImageMultimodalTasks(
	ctx context.Context,
	knowledge *types.Knowledge,
	kb *types.KnowledgeBase,
	images []docparser.StoredImage,
	chunks []types.ParsedChunk,
	metadata map[string]string,
) error {
	if s.task == nil || len(images) == 0 {
		return nil
	}

	redisKey := multimodalPendingKey(knowledge.ID)
	counterBatch := uuid.NewString()
	// The counter has to be seeded BEFORE the first task is enqueued: an image
	// task that finishes early would otherwise decrement a key we are about to
	// overwrite, and its slot would be counted twice. The cost of seeding
	// first is that a slot whose task never reaches the queue has no owner to
	// drain it — releaseUnownedMultimodalSlots settles that after the fan-out.
	if err := seedMultimodalCounter(ctx, s.redisClient, redisKey, counterBatch, int64(len(images))); err != nil {
		return fmt.Errorf("seed multimodal counter for %s: %w", knowledge.ID, err)
	}

	ops, err := buildImageTasks(ctx, knowledge, kb, images, chunks, metadata, counterBatch)
	if err != nil {
		return err
	}
	enqueued := 0
	for _, op := range ops {
		if ctx.Err() != nil {
			break // Release slots without an owner below.
		}
		task := asynq.NewTask(types.TypeImageMultimodal, op.Payload,
			asynq.Queue(types.QueueMultimodal), asynq.MaxRetry(3), asynq.Timeout(30*time.Minute))
		if _, err := s.task.Enqueue(task); err != nil {
			logger.Warnf(ctx, "Failed to enqueue image multimodal task for %s: %v", knowledge.ID, err)
			continue
		}
		enqueued++
		logger.Infof(ctx, "Enqueued image:multimodal task for %s", knowledge.ID)
	}

	return s.releaseUnownedMultimodalSlots(
		ctx, knowledge, redisKey, counterBatch, len(images), enqueued,
	)
}

func buildImageTasks(ctx context.Context, knowledge *types.Knowledge, kb *types.KnowledgeBase,
	images []docparser.StoredImage, chunks []types.ParsedChunk, metadata map[string]string, counterBatch string,
) ([]*types.TaskPendingOp, error) {
	attempt := attemptFromCtx(ctx)
	lang := types.LanguageFromContextOrDefault(ctx)
	// Resolve the image pipeline settings once for the whole fan-out: the image
	// action policy and the pipeline switch travel with each task so the worker
	// needs no second config lookup, and so a task keeps the policy it was
	// enqueued with even if the knowledge base is reconfigured meanwhile.
	overrides, _ := knowledge.ProcessOverrides()
	eff := ResolveProcessConfig(kb, overrides)

	// Mixed PDFs contain both page renders and native figures. Older parsers
	// provide only the document-wide source, which remains the fallback.
	var imageSourceTypes map[string]string
	if raw := metadata["image_source_types"]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &imageSourceTypes); err != nil {
			logger.Warnf(ctx, "Invalid image source metadata for knowledge %s: %v", knowledge.ID, err)
			imageSourceTypes = nil
		}
	}

	ops := make([]*types.TaskPendingOp, 0, len(images))
	for idx, img := range images {
		// Match image to the ParsedChunk whose content contains the image URL.
		// ChunkID was populated by processChunks with the real DB UUID.
		chunkID := imageChunkOwner(img.ServingURL, chunks)
		if chunkID == "" {
			logger.Warnf(ctx, "Image has no owning text chunk: knowledge=%s image=%s", knowledge.ID, img.ServingURL)
		}
		imageSourceType := metadata["image_source_type"]
		if source := imageSourceTypes[img.OriginalRef]; source != "" {
			imageSourceType = source
		}

		payload := types.ImageMultimodalPayload{
			TenantID:            knowledge.TenantID,
			KnowledgeID:         knowledge.ID,
			KnowledgeBaseID:     kb.ID,
			ChunkID:             chunkID,
			ImageURL:            img.ServingURL,
			ImagePipelineID:     eff.ImagePipelineID,
			ImagePipelineParams: eff.ImagePipelineParams,
			ImageAttrsEnabled:   eff.ImageAttrsEnabled,
			ImageActions:        eff.ImageActions,
			Language:            lang,
			ImageSourceType:     imageSourceType,
			Attempt:             attempt,
			SkipWiki:            skipWikiFromCtx(ctx),
			ImageIndex:          idx,
			CounterBatch:        counterBatch,
			SourceLocators:      img.SourceLocators,
			ImageVectorEnabled:  &eff.ImageVectorEnabled,
		}

		langfuse.InjectTracing(ctx, &payload)
		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}

		ops = append(ops, &types.TaskPendingOp{Payload: payloadBytes})
	}
	return ops, nil
}

// releaseUnownedMultimodalSlots settles the multimodal fan-in counter against
// what actually reached the queue.
//
// Every enqueued image task drains exactly one slot when it exits terminally,
// and the knowledge only leaves "processing" once the counter reaches zero. A
// slot whose task was never enqueued (payload marshal failure, asynq refusing
// the write) has no owner, so without this release the counter stalls above
// zero, post-process is never triggered, and the row sits in "processing"
// until the housekeeping sweep fails it an hour later — which reaches the user
// as an unexplained parse failure. This mirrors the shortfall release
// KnowledgePostProcess already performs for its own enrichment subtasks.
func (s *knowledgeService) releaseUnownedMultimodalSlots(
	ctx context.Context,
	knowledge *types.Knowledge,
	redisKey, counterBatch string,
	planned, enqueued int,
) error {
	if enqueued == 0 {
		// No task exists to finalize this knowledge, whatever the counter
		// says. Drive post-process directly so the row completes on the
		// chunks that were already indexed instead of waiting to be swept.
		logger.Warnf(ctx,
			"[ImageMultimodal] No image task enqueued for %s (planned=%d); enqueueing post-process directly",
			knowledge.ID, planned)
		// Detached like the shortfall path below: a cancelled parent
		// context would otherwise leave the seeded key to expire on its
		// own 24h TTL.
		dctx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), finalizeSubtaskDetachedTimeout)
		deleteMultimodalCounter(dctx, s.redisClient, redisKey, counterBatch)
		cancel()
		return s.enqueueKnowledgePostProcessTask(ctx, knowledge)
	}

	shortfall := planned - enqueued
	if shortfall <= 0 {
		return nil
	}
	logger.Warnf(ctx,
		"[ImageMultimodal] Releasing %d un-enqueued image slot(s) for %s (planned=%d enqueued=%d)",
		shortfall, knowledge.ID, planned, enqueued)
	// Detached ctx, for the same reason KnowledgePostProcess detaches its own
	// releases: these slots have no other path to drain, so a parent context
	// cancelled mid-fan-out (graceful shutdown) must not skip the release.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalizeSubtaskDetachedTimeout)
	defer cancel()
	pending, current, err := s.decrMultimodalSlots(rctx, redisKey, counterBatch, int64(shortfall))
	if err != nil {
		// Giving up here puts the row back in the state this whole fix exists
		// to remove: a counter no task can drain, recovered only by the
		// housekeeping sweep an hour later. Say so at error level so it is
		// greppable, rather than hiding it in a warning.
		logger.Errorf(ctx,
			"Failed to release %d multimodal slot(s) for %s after %d attempts: %v; "+
				"row will be left to the housekeeping sweep",
			shortfall, knowledge.ID, multimodalSlotReleaseAttempts, err)
		return nil
	}
	if current && pending <= 0 {
		// Every enqueued sibling had already finished, so the release owns the
		// finalize. Ordering is safe either way: the slots we just drained have
		// no task behind them, so exactly one path reaches zero.
		if err := s.enqueueKnowledgePostProcessTask(ctx, knowledge); err != nil {
			return err
		}
		deleteMultimodalCounter(rctx, s.redisClient, redisKey, counterBatch)
	}
	return nil
}

// multimodalSlotReleaseAttempts bounds the retry on the release decrement.
//
// The release is the only thing that can ever drain an un-owned slot, so a
// single transient Redis error must not be the end of it — that would strand
// the row exactly as it did before this fix. Attempts stay small because they
// share the detached context's budget, and the housekeeping sweep is still the
// backstop when Redis is genuinely down.
//
// DECRBY is not idempotent, so a retry after a lost reply can over-decrement.
// That is the safe direction to fail in: an over-decrement finalizes early
// (post-process may miss some OCR / caption chunks, and repeat deliveries are
// already handled by its non-processing-status branch), whereas not retrying
// strands the document in "processing" for an hour.
const multimodalSlotReleaseAttempts = 3

// multimodalSlotReleaseBackoff is the unit of linear backoff between release
// attempts, small enough that all attempts fit the detached 10s budget.
const multimodalSlotReleaseBackoff = 100 * time.Millisecond

// decrMultimodalSlots decrements the fan-in counter by `by`, retrying transient
// Redis failures, and returns the resulting count.
func (s *knowledgeService) decrMultimodalSlots(
	ctx context.Context, redisKey, counterBatch string, by int64,
) (int64, bool, error) {
	var lastErr error
	for attempt := 1; attempt <= multimodalSlotReleaseAttempts; attempt++ {
		pending, current, err := decrementMultimodalCounter(ctx, s.redisClient, redisKey, counterBatch, by)
		if err == nil {
			return pending, current, nil
		}
		lastErr = err
		if attempt == multimodalSlotReleaseAttempts {
			break
		}
		logger.Warnf(ctx, "multimodal slot release attempt %d/%d failed for %s: %v",
			attempt, multimodalSlotReleaseAttempts, redisKey, err)
		select {
		case <-time.After(time.Duration(attempt) * multimodalSlotReleaseBackoff):
		case <-ctx.Done():
			return 0, false, ctx.Err()
		}
	}
	return 0, false, lastErr
}
