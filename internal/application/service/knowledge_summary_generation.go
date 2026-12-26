package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// applyRetryableSummaryFailureState keeps an existing description visible
// while another attempt is queued, then publishes the deterministic fallback
// and marks only the summary subtask failed after the retry budget is exhausted.
func applyRetryableSummaryFailureState(
	knowledge *types.Knowledge, textChunks []*types.Chunk, willRetry bool,
) string {
	knowledge.UpdatedAt = time.Now()
	if willRetry {
		knowledge.SummaryStatus = types.SummaryStatusPending
		return ""
	}
	fallback := firstTextChunkSummaryFallback(textChunks)
	knowledge.Description = fallback
	knowledge.Profile = nil
	knowledge.SummaryStatus = types.SummaryStatusFailed
	return fallback
}

// saveSummaryState persists only the columns the summary task owns. The task
// holds a row snapshot across its LLM call; a full-row save of it wrote the
// parse status of that moment back over a cancel, a housekeeping failure or
// a reparse that landed meanwhile. Over a reparse it put "finalizing" on the
// new run's "processing" row, whose post-process then found the row no
// longer processing, skipped its fan-out and left it stuck.
func (s *knowledgeService) saveSummaryState(ctx context.Context, k *types.Knowledge) error {
	return s.saveSummary(ctx, k, nil, nil)
}

func (s *knowledgeService) saveSummary(
	ctx context.Context, k *types.Knowledge, create *types.Chunk, updates []*types.Chunk,
) error {
	if k.UpdatedAt.IsZero() {
		k.UpdatedAt = time.Now()
	}
	if store, ok := s.repo.(repository.KnowledgeIndexStore); ok {
		saved, err := store.SaveAttemptSummary(ctx, k, attemptFromCtx(ctx), create, updates)
		if err == nil && !saved {
			return ErrSummaryRefreshStale
		}
		return err
	}
	if err := s.repo.UpdateKnowledgeColumns(ctx, k.ID, map[string]any{
		"description": k.Description, "profile": k.Profile,
		"summary_status": k.SummaryStatus, "updated_at": k.UpdatedAt,
	}); err != nil {
		return err
	}
	for _, c := range updates {
		if err := s.chunkRepo.UpdateChunk(ctx, c); err != nil {
			return err
		}
	}
	if create != nil {
		return s.chunkRepo.CreateChunks(ctx, []*types.Chunk{create})
	}
	return nil
}

// ProcessSummaryGeneration handles async summary generation task
func (s *knowledgeService) ProcessSummaryGeneration(ctx context.Context, t *asynq.Task) (retErr error) {
	var payload types.SummaryGenerationPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		logger.Errorf(ctx, "Failed to unmarshal summary generation payload: %v", err)
		return nil // Don't retry on unmarshal error
	}
	logger.Infof(ctx, "Processing summary generation for knowledge: %s", payload.KnowledgeID)

	// Set tenant and language context
	ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	// A newer attempt (re-upload / edit / reparse) has superseded this one:
	// skip before opening the span or registering the FinalizeSubtask defer
	// so we neither read stale chunks nor decrement the new attempt's counter.
	if attemptSuperseded(ctx, s.tracker(), payload.KnowledgeID, payload.Attempt) {
		logger.Infof(ctx, "summary: attempt %d superseded for %s, skipping stale enrichment",
			payload.Attempt, payload.KnowledgeID)
		return nil
	}
	ctx = withAttempt(ctx, payload.Attempt)
	if payload.Refresh {
		var err error
		ctx, err = restoreSummaryRefreshTenantInfo(ctx, s.tenantRepo, payload.TenantID)
		if err == nil {
			_, err = s.regenerateKnowledgeSummary(ctx, payload.KnowledgeID)
		}
		if err != nil {
			if errors.Is(err, repository.ErrKnowledgeNotFound) || errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
				return nil
			}
			if errors.Is(err, ErrSummaryRefreshStale) {
				logger.Infof(ctx, "Discarding stale summary refresh for knowledge %s", payload.KnowledgeID)
				return nil
			}
			logger.Warnf(ctx, "Summary refresh failed for knowledge %s: %v", payload.KnowledgeID, err)
			if errors.Is(err, errInsufficientSummaryContent) {
				return nil
			}
			return err
		}
		return nil
	}

	// Open a subspan under the parent attempt's postprocess stage so the
	// trace surface shows the real summary-generation duration (LLM call
	// + chunk write + index) instead of just the upstream's enqueue time.
	// Closes via the deferred handler below — every return path lands in
	// the defer, including the early returns ahead.
	span := s.beginPostprocessSubspan(ctx, payload.KnowledgeID, payload.Attempt, "postprocess.summary",
		types.JSONMap{
			"language": payload.Language,
		})
	var summaryErr error
	summaryOut := types.JSONMap{}
	// profileKB is the knowledge base once loaded; the deferred handler uses
	// it to schedule the knowledge-base description refresh on terminal exit.
	var profileKB *types.KnowledgeBase
	defer func() {
		// Decrement the parent's enrichment counter on terminal exit.
		// "Terminal" is keyed on the value RETURNED to asynq, not on
		// summaryErr: several branches record a failure on the span
		// (summaryErr != nil) yet deliberately `return nil` so asynq does
		// NOT retry (e.g. insufficient text content or a deleted parent).
		// Those are terminal and must drain — keying on
		// summaryErr would skip them and leave the row stuck in
		// "finalizing". When we DO return an error asynq will retry, so
		// we only drain on the final attempt.
		finalizeSubtaskDetached(ctx, s.repo, payload.KnowledgeID, "summary",
			retErr, false, isTerminalTaskExit(ctx, retErr), payload.Attempt)
		// Every terminal exit changes what the knowledge-base aggregation
		// sees (a new profile, a cleared one, or a document that will never
		// get one), so the debounced refresh is requested regardless of
		// outcome. It is a no-op unless the KB opted in.
		if retErr == nil && profileKB != nil {
			_ = requestKnowledgeBaseProfileRefresh(ctx, s.task, profileKB, false)
		}
		if span == nil {
			return
		}
		if summaryErr != nil {
			s.failPostprocessSubspan(ctx, span, "SUMMARY_FAILED", summaryErr.Error(), summaryErr)
		} else {
			s.endPostprocessSubspan(ctx, span, summaryOut)
		}
	}()

	// Get knowledge base
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, payload.KnowledgeBaseID)
	if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
		return nil
	}
	if err != nil {
		logger.Errorf(ctx, "Failed to get knowledge base: %v", err)
		summaryErr = err
		return err
	}
	// Capture the resolved model id on the span output the moment we
	// know it — debugging "summary stage took 60s" benefits hugely from
	// seeing WHICH chat model was actually used (kb config drift, fall-
	// throughs to a slow upstream, etc.).
	summaryOut["model_id"] = kb.SummaryModelID
	profileKB = kb

	if kb.SummaryModelID == "" {
		logger.Warn(ctx, "Knowledge base summary model ID is empty, skipping summary generation")
		_ = s.repo.UpdateKnowledgeColumn(ctx, payload.KnowledgeID, "summary_status", types.SummaryStatusFailed)
		summaryOut["skipped"] = "no_summary_model"
		return nil
	}

	// Get knowledge
	knowledge, err := s.repo.GetKnowledgeByID(ctx, payload.TenantID, payload.KnowledgeID)
	if errors.Is(err, repository.ErrKnowledgeNotFound) {
		return nil
	}
	if err != nil {
		logger.Errorf(ctx, "Failed to get knowledge: %v", err)
		summaryErr = err
		return err
	}
	// Short-circuit when the user cancelled parsing or the row is being deleted.
	if knowledge != nil {
		switch knowledge.ParseStatus {
		case types.ParseStatusCancelled, types.ParseStatusDeleting:
			logger.Infof(ctx, "Summary generation: knowledge aborted (%s), skipping: %s",
				knowledge.ParseStatus, payload.KnowledgeID)
			summaryOut["skipped"] = "knowledge_" + knowledge.ParseStatus
			return nil
		}
	}

	// Helper function to mark summary as failed
	markSummaryFailed := func() {
		knowledge.SummaryStatus = types.SummaryStatusFailed
		knowledge.UpdatedAt = time.Now()
		if err := s.saveSummaryState(ctx, knowledge); err != nil {
			logger.Warnf(ctx, "Failed to update summary status to failed: %v", err)
		}
	}

	// Get text chunks for this knowledge
	chunks, err := s.chunkService.ListChunksByKnowledgeID(ctx, payload.KnowledgeID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get chunks: %v", err)
		if errors.Is(err, repository.ErrChunkNotFound) || errors.Is(err, repository.ErrKnowledgeNotFound) {
			markSummaryFailed()
			return nil
		}
		if isFinalAsynqAttempt(ctx) {
			markSummaryFailed()
		}
		summaryErr = err
		return err
	}

	// Filter text chunks only
	textChunks := make([]*types.Chunk, 0)
	for _, chunk := range chunks {
		if chunk.ChunkType == types.ChunkTypeText {
			textChunks = append(textChunks, chunk)
		}
	}
	summaryOut["text_chunks"] = len(textChunks)

	if len(textChunks) == 0 {
		logger.Infof(ctx, "No text chunks found for knowledge: %s", payload.KnowledgeID)
		knowledge.Description = ""
		knowledge.Profile = nil
		knowledge.SummaryStatus = types.SummaryStatusFailed
		knowledge.UpdatedAt = time.Now()
		if err := s.saveSummaryState(ctx, knowledge); err != nil {
			logger.Warnf(ctx, "Failed to mark summary failed for knowledge without text chunks: %v", err)
		}
		summaryOut["skipped"] = "no_text_chunks"
		return nil
	}

	// Sort chunks by ChunkIndex for proper ordering
	sort.Slice(textChunks, func(i, j int) bool {
		return textChunks[i].ChunkIndex < textChunks[j].ChunkIndex
	})

	// An earlier run of this task generated and saved the summary, then
	// failed while indexing it. Retry only the index write: calling the LLM
	// again would bill the same summary once more and add another summary
	// chunk next to the one already saved.
	//
	// "completed" alone identifies that case: post-processing resets
	// summary_status to "pending" before it queues a new summary task.
	// Refresh tasks never reach this check; they return through
	// regenerateKnowledgeSummary near the top of this function. The retry count
	// is not checked, because an admin re-running an archived task (for
	// example after fixing a rejected embedding key) starts again at zero.
	if knowledge.SummaryStatus == types.SummaryStatusCompleted && kb.NeedsEmbeddingModel() {
		// ListChunksByKnowledgeID is text-only, so summary chunks need their own read.
		savedSummaryChunks, err := s.chunkRepo.ListChunksByKnowledgeIDAndTypes(
			ctx, payload.TenantID, payload.KnowledgeID, []types.ChunkType{types.ChunkTypeSummary},
		)
		if err != nil {
			summaryErr = err
			return fmt.Errorf("list saved summary chunks: %w", err)
		}
		if summaryChunk := storedSummaryChunk(savedSummaryChunks, textChunks[0].ID); summaryChunk != nil {
			logger.Infof(ctx, "Summary already generated for knowledge %s, retrying only its index write",
				payload.KnowledgeID)
			summaryOut["summary_reused"] = true
			knowledge.SummaryStatus = types.SummaryStatusCompleted
			knowledge.UpdatedAt = time.Now()
			if err := s.saveSummaryState(ctx, knowledge); err != nil {
				if errors.Is(err, ErrSummaryRefreshStale) {
					summaryOut["skipped"] = "attempt_superseded"
					return nil
				}
				summaryErr = err
				return fmt.Errorf("restore completed summary status: %w", err)
			}
			if err := s.indexSummaryChunk(ctx, kb, knowledge, summaryChunk); err != nil {
				summaryErr = err
				return err
			}
			summaryOut["summary_chunk_indexed"] = true
			summaryOut["status"] = "completed"
			return nil
		}
	}

	// Mark the summary as processing only now that it has to be generated.
	// Writing it earlier would overwrite "completed" and, if a read above
	// failed, hide the saved summary from the next retry.
	knowledge.SummaryStatus = types.SummaryStatusProcessing
	knowledge.UpdatedAt = time.Now()
	if err := s.saveSummaryState(ctx, knowledge); err != nil {
		if errors.Is(err, ErrSummaryRefreshStale) {
			return nil
		}
		return err
	}

	summaryMetadataVersion := string(knowledge.CustomMetadata)
	handleRetryableSummaryFailure := func(generationErr error) error {
		summaryErr = generationErr
		summaryOut["error"] = previewText(generationErr.Error(), 500)
		summaryOut["error_type"] = fmt.Sprintf("%T", generationErr)

		if summaryTaskWillRetry(ctx) {
			applyRetryableSummaryFailureState(knowledge, textChunks, true)
			if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
				logger.Warnf(ctx, "Failed to mark summary pending for retry: %v", updateErr)
			}
			summaryOut["retrying"] = true
			return fmt.Errorf("summary generation attempt failed: %w", generationErr)
		}

		// Before publishing the terminal fallback, make sure its source still
		// matches the chunks and metadata captured for this attempt.
		stale, staleErr := summarySourceChanged(
			ctx, s.repo, s.chunkRepo, payload.TenantID, payload.KnowledgeID,
			summaryMetadataVersion, textChunks,
		)
		if staleErr != nil {
			logger.Errorf(ctx, "Failed to verify summary fallback freshness for knowledge %s: %v",
				payload.KnowledgeID, staleErr)
			markSummaryFailed()
			summaryErr = staleErr
			return fmt.Errorf("verify summary fallback freshness: %w", staleErr)
		}
		if stale {
			logger.Infof(ctx, "Discarding stale summary fallback for knowledge %s", payload.KnowledgeID)
			summaryOut["skipped"] = "content_revision_changed"
			return nil
		}

		fallback := applyRetryableSummaryFailureState(knowledge, textChunks, false)
		if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
			logger.Errorf(ctx, "Failed to save terminal summary fallback: %v", updateErr)
			summaryErr = updateErr
			return fmt.Errorf("save terminal summary fallback: %w", updateErr)
		}
		if fallback == "" {
			summaryOut["fallback"] = "empty"
		} else {
			summaryOut["fallback"] = "first_chunk"
		}
		summaryOut["fallback_chars"] = len([]rune(fallback))
		return fmt.Errorf("summary generation exhausted retries: %w", generationErr)
	}

	// Initialize chat model for summary. Model resolution failures use the same
	// retry budget and terminal first-chunk fallback as LLM request failures.
	chatModel, err := s.modelService.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get chat model: %v", err)
		return handleRetryableSummaryFailure(fmt.Errorf("get chat model: %w", err))
	}

	// Generate summary
	summaryResult, err := s.getSummary(ctx, chatModel, knowledge, textChunks)
	if err != nil {
		logger.Errorf(ctx, "Failed to generate summary for knowledge %s: %v", payload.KnowledgeID, err)
		// Surface the underlying LLM/IO error on the span so the trace UI
		// can explain "why did this stage take 60s and then fall back?"
		// without forcing the operator to grep worker logs. We also capture
		// the error type to disambiguate timeouts from upstream HTTP errors
		// (deadline exceeded vs unexpected EOF vs 5xx, etc.).
		summaryOut["error"] = previewText(err.Error(), 500)
		summaryOut["error_type"] = fmt.Sprintf("%T", err)
		// For the insufficient-content case (scanned PDF without OCR, etc.)
		// we deliberately do NOT fall back to the first chunk's raw content,
		// since that chunk is typically just a bare markdown image reference
		// and surfacing it in the description is misleading.
		if errors.Is(err, errInsufficientSummaryContent) {
			knowledge.Description = ""
			knowledge.Profile = nil
			knowledge.SummaryStatus = types.SummaryStatusFailed
			knowledge.UpdatedAt = time.Now()
			if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
				logger.Errorf(ctx, "Failed to mark summary as failed: %v", updateErr)
				summaryErr = updateErr
				return fmt.Errorf("failed to update knowledge: %w", updateErr)
			}
			summaryOut["fallback"] = "insufficient_content"
			summaryErr = err
			return nil
		}
		return handleRetryableSummaryFailure(err)
	}
	// Do not publish an answer derived from a superseded chunk or metadata
	// version. A user can explicitly refresh again from the latest revision.
	staleSummary, staleErr := summarySourceChanged(
		ctx, s.repo, s.chunkRepo, payload.TenantID, payload.KnowledgeID, summaryMetadataVersion, textChunks,
	)
	if staleErr != nil {
		logger.Errorf(ctx, "Failed to verify summary freshness for knowledge %s: %v", payload.KnowledgeID, staleErr)
		markSummaryFailed()
		summaryErr = staleErr
		return fmt.Errorf("verify summary freshness: %w", staleErr)
	}
	if staleSummary {
		logger.Infof(ctx, "Discarding stale summary for knowledge %s", payload.KnowledgeID)
		summaryOut["skipped"] = "content_revision_changed"
		return nil
	}

	// Update knowledge description and structured profile
	summary := summaryResult.Summary
	knowledge.Description = summary
	knowledge.Profile = summaryResult.Profile
	knowledge.SummaryStatus = types.SummaryStatusCompleted
	knowledge.UpdatedAt = time.Now()
	summaryOut["summary_chars"] = len([]rune(summary))
	summaryOut["has_profile"] = summaryResult.Profile != nil
	// Preview the generated summary on the span output so the trace
	// viewer can show "this is what the LLM produced" at a glance,
	// without hopping to the knowledge-detail page. Capped to keep
	// span rows compact.
	summaryOut["summary_preview"] = previewText(summary, 240)
	// Create summary chunk and index it — only when RAG indexing is enabled.
	// Wiki-only KBs don't need summary chunks in the vector index.
	var summaryChunk *types.Chunk
	if strings.TrimSpace(summary) != "" && kb.NeedsEmbeddingModel() {
		// Get max chunk index
		maxChunkIndex := 0
		for _, chunk := range chunks {
			if chunk.ChunkIndex > maxChunkIndex {
				maxChunkIndex = chunk.ChunkIndex
			}
		}

		// Embed only the LLM-generated summary in the indexed chunk.
		// We deliberately omit knowledge.FileName here: filenames are an
		// unreliable signal (e.g. "MX5280.pdf" for a scanned legal letter)
		// and surfacing them in retrieved RAG context can re-introduce the
		// hallucination vector this branch is meant to close.
		summaryChunk = &types.Chunk{
			ID:              uuid.New().String(),
			TenantID:        knowledge.TenantID,
			KnowledgeID:     knowledge.ID,
			KnowledgeBaseID: knowledge.KnowledgeBaseID,
			Content:         buildSummaryChunkContent(summary, summaryResult.Profile),
			ChunkIndex:      maxChunkIndex + 1,
			IsEnabled:       true,
			CreatedAt:       time.Now(),
			UpdatedAt:       time.Now(),
			StartAt:         0,
			EndAt:           0,
			ChunkType:       types.ChunkTypeSummary,
			ParentChunkID:   textChunks[0].ID,
		}
	}
	if err := s.saveSummary(ctx, knowledge, summaryChunk, nil); err != nil {
		if errors.Is(err, ErrSummaryRefreshStale) {
			summaryOut["skipped"] = "attempt_superseded"
			return nil
		}
		summaryErr = err
		return fmt.Errorf("save document summary: %w", err)
	}
	if summaryChunk != nil {
		if err := s.indexSummaryChunk(ctx, kb, knowledge, summaryChunk); err != nil {
			summaryErr = err
			return err
		}
		summaryOut["summary_chunk_indexed"] = true
	}

	logger.Infof(ctx, "Successfully generated summary for knowledge: %s", payload.KnowledgeID)
	summaryOut["status"] = "completed"
	return nil
}

// storedSummaryChunk returns the summary chunk an earlier run of this task
// saved for the current text, or nil. A summary chunk hangs off the first text
// chunk, so one pointing elsewhere was built from different content. The
// newest one wins when earlier retries left duplicates behind (they share a
// chunk index, so creation time decides).
func storedSummaryChunk(chunks []*types.Chunk, firstTextChunkID string) *types.Chunk {
	var stored *types.Chunk
	for _, chunk := range chunks {
		if chunk.ChunkType != types.ChunkTypeSummary || chunk.ParentChunkID != firstTextChunkID ||
			strings.TrimSpace(chunk.Content) == "" {
			continue
		}
		if stored == nil || chunk.CreatedAt.After(stored.CreatedAt) {
			stored = chunk
		}
	}
	return stored
}

// indexSummaryChunk writes the summary chunk to the knowledge base's vector
// index. A permanent embedding rejection is wrapped with asynq.SkipRetry.
func (s *knowledgeService) indexSummaryChunk(
	ctx context.Context, kb *types.KnowledgeBase, knowledge *types.Knowledge, summaryChunk *types.Chunk,
) error {
	tenantInfo, err := s.tenantRepo.GetTenantByID(ctx, knowledge.TenantID)
	if err != nil {
		logger.Errorf(ctx, "Failed to get tenant info: %v", err)
		return fmt.Errorf("failed to get tenant info: %w", err)
	}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenantInfo)

	retrieveEngine, err := retriever.CreateRetrieveEngineForKB(
		ctx, s.retrieveEngine, s.ownership, tenantInfo.ID, kb.VectorStoreID)
	if err != nil {
		logger.Errorf(ctx, "Failed to init retrieve engine: %v", err)
		return fmt.Errorf("failed to init retrieve engine: %w", err)
	}

	embeddingModel, err := getEmbeddingModelForTenant(
		ctx, s.modelService, kb.EmbeddingModelID, kb.TenantID,
	)
	if err != nil {
		logger.Errorf(ctx, "Failed to get embedding model: %v", err)
		return fmt.Errorf("failed to get embedding model: %w", err)
	}

	indexInfo := []*types.IndexInfo{{
		Content:         summaryChunk.Content,
		SourceID:        summaryChunk.ID,
		SourceType:      types.ChunkSourceType,
		ChunkID:         summaryChunk.ID,
		KnowledgeID:     knowledge.ID,
		KnowledgeBaseID: knowledge.KnowledgeBaseID,
		IsEnabled:       true,
	}}
	if err := retrieveEngine.BatchIndex(ctx, embeddingModel, indexInfo); err != nil {
		logger.Errorf(ctx, "Failed to index summary chunk: %v", err)
		return stopRetryOnPermanentEmbedding(fmt.Errorf("failed to index summary chunk: %w", err))
	}
	logger.Infof(ctx, "Successfully indexed summary chunk for knowledge: %s", knowledge.ID)
	return nil
}

// RegenerateKnowledgeSummary refreshes both the knowledge description and the
// summary chunk(s), then reindexes only those summary chunks. It is
// intentionally idempotent.
func (s *knowledgeService) RegenerateKnowledgeSummary(
	ctx context.Context, knowledgeID string,
) (*types.Knowledge, error) {
	return s.regenerateKnowledgeSummary(withAttempt(ctx, s.tracker().LatestAttempt(ctx, knowledgeID)), knowledgeID)
}

func (s *knowledgeService) regenerateKnowledgeSummary(
	ctx context.Context, knowledgeID string,
) (*types.Knowledge, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	knowledge, err := s.repo.GetKnowledgeByID(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, knowledge.KnowledgeBaseID)
	if err != nil {
		return nil, err
	}
	if kb.SummaryModelID == "" {
		return nil, fmt.Errorf("summary model is not configured")
	}
	allChunks, err := s.chunkRepo.ListChunksByKnowledgeID(ctx, tenantID, knowledgeID)
	if err != nil {
		return nil, err
	}
	textChunks := make([]*types.Chunk, 0)
	for _, chunk := range allChunks {
		if chunk.ChunkType == types.ChunkTypeText && chunk.IsEnabled {
			textChunks = append(textChunks, chunk)
		}
	}
	if len(textChunks) == 0 {
		knowledge.Description = ""
		knowledge.Profile = nil
		knowledge.SummaryStatus = types.SummaryStatusFailed
		knowledge.UpdatedAt = time.Now()
		if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
			return knowledge, updateErr
		}
		_ = requestKnowledgeBaseProfileRefresh(ctx, s.task, kb, false)
		return knowledge, errInsufficientSummaryContent
	}
	sort.Slice(textChunks, func(i, j int) bool {
		return textChunks[i].ChunkIndex < textChunks[j].ChunkIndex
	})
	metadataVersion := string(knowledge.CustomMetadata)
	knowledge.SummaryStatus = types.SummaryStatusProcessing
	if err := s.saveSummaryState(ctx, knowledge); err != nil {
		return nil, err
	}
	handleGenerationFailure := func(generationErr error) (*types.Knowledge, error) {
		if errors.Is(generationErr, errInsufficientSummaryContent) {
			knowledge.Description = ""
			knowledge.Profile = nil
			knowledge.SummaryStatus = types.SummaryStatusFailed
			knowledge.UpdatedAt = time.Now()
			if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
				return knowledge, updateErr
			}
			return knowledge, generationErr
		}
		if summaryTaskWillRetry(ctx) {
			applyRetryableSummaryFailureState(knowledge, textChunks, true)
			if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
				logger.Warnf(ctx, "Failed to mark summary refresh pending for retry: %v", updateErr)
			}
			return knowledge, generationErr
		}

		stale, staleErr := summarySourceChanged(
			ctx, s.repo, s.chunkRepo, tenantID, knowledgeID, metadataVersion, textChunks,
		)
		if staleErr != nil {
			knowledge.SummaryStatus = types.SummaryStatusFailed
			_ = s.saveSummaryState(ctx, knowledge)
			return knowledge, fmt.Errorf("verify summary fallback freshness: %w", staleErr)
		}
		if stale {
			return knowledge, ErrSummaryRefreshStale
		}

		applyRetryableSummaryFailureState(knowledge, textChunks, false)
		if updateErr := s.saveSummaryState(ctx, knowledge); updateErr != nil {
			return knowledge, updateErr
		}
		return knowledge, generationErr
	}

	chatModel, err := s.modelService.GetChatModel(ctx, kb.SummaryModelID)
	if err != nil {
		return handleGenerationFailure(fmt.Errorf("get chat model: %w", err))
	}
	summaryResult, err := s.getSummary(ctx, chatModel, knowledge, textChunks)
	if err != nil {
		return handleGenerationFailure(err)
	}
	stale, err := summarySourceChanged(
		ctx, s.repo, s.chunkRepo, tenantID, knowledgeID, metadataVersion, textChunks,
	)
	if err != nil {
		return nil, fmt.Errorf("verify summary freshness: %w", err)
	}
	if stale {
		logger.Infof(ctx, "Discarding stale summary refresh for knowledge %s", knowledgeID)
		return nil, ErrSummaryRefreshStale
	}
	summary := summaryResult.Summary
	knowledge.Description = summary
	knowledge.Profile = summaryResult.Profile
	knowledge.SummaryStatus = types.SummaryStatusCompleted
	knowledge.UpdatedAt = time.Now()
	var create *types.Chunk
	var updates []*types.Chunk
	if kb.NeedsEmbeddingModel() {
		summaryChunkContent := buildSummaryChunkContent(summary, summaryResult.Profile)
		maxIndex := 0
		for _, chunk := range allChunks {
			if chunk.ChunkIndex > maxIndex {
				maxIndex = chunk.ChunkIndex
			}
		}
		// allChunks holds text chunks only, so it can never carry the existing
		// summary chunk. Scanning it for one always came up empty, which left
		// every refresh appending a new summary chunk beside the stale one --
		// and a stale summary stays enabled and indexed, so content the user
		// edited out of the document kept being retrievable through it.
		existingSummaries, err := s.chunkRepo.ListChunksByKnowledgeIDAndTypes(
			ctx, tenantID, knowledgeID, []types.ChunkType{types.ChunkTypeSummary},
		)
		if err != nil {
			return nil, err
		}
		updates = existingSummaries
		for _, chunk := range updates {
			chunk.Content = summaryChunkContent
			chunk.SourceContent = chunk.Content
			chunk.IsEnabled = true
			chunk.UpdatedAt = time.Now()
		}
		if len(updates) == 0 {
			create = &types.Chunk{
				ID: uuid.NewString(), TenantID: tenantID, KnowledgeID: knowledge.ID,
				KnowledgeBaseID: knowledge.KnowledgeBaseID, Content: summaryChunkContent,
				ChunkIndex: maxIndex + 1, IsEnabled: true, ChunkType: types.ChunkTypeSummary,
				ParentChunkID: textChunks[0].ID, CreatedAt: time.Now(), UpdatedAt: time.Now(),
			}
		}
	}
	if err := s.saveSummary(ctx, knowledge, create, updates); err != nil {
		return nil, err
	}
	defer func() { _ = requestKnowledgeBaseProfileRefresh(ctx, s.task, kb, false) }()
	if create != nil {
		updates = []*types.Chunk{create}
	}
	if len(updates) > 0 {
		if err := s.updateChunkVector(ctx, knowledge.KnowledgeBaseID, updates); err != nil {
			return nil, err
		}
	}
	return knowledge, nil
}
