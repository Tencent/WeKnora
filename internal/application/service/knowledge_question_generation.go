package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	werrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/searchutil"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
)

// ProcessQuestionGeneration handles async question generation task. It
// dispatches between the batched fan-out path (current: one task per window of
// text chunks, payload.ChunkIDs set) and the legacy whole-knowledge path (kept
// for tasks enqueued before fan-out shipped, no chunk ids). A lone ChunkID
// (from an interim per-chunk build) is treated as a one-element batch.
func (s *knowledgeService) ProcessQuestionGeneration(ctx context.Context, t *asynq.Task) error {
	var payload types.QuestionGenerationPayload
	if err := json.Unmarshal(t.Payload(), &payload); err != nil {
		logger.Errorf(ctx, "Failed to unmarshal question generation payload: %v", err)
		return nil // Don't retry on unmarshal error
	}
	if len(payload.ChunkIDs) == 0 && payload.ChunkID != "" {
		payload.ChunkIDs = []string{payload.ChunkID}
	}
	if len(payload.ChunkIDs) == 0 {
		return s.processQuestionGenerationForKnowledge(ctx, payload)
	}
	return s.processQuestionGenerationForChunks(ctx, payload)
}

// processQuestionGenerationForChunks generates questions for a batch (window)
// of text chunks. This is the batched fan-out path (one asynq task per
// questionGenChunkBatchSize chunks), aligned with the graph-extract
// TypeChunkExtract pattern: independent retry, per-batch cancellation, and a
// postprocess.question.batch[i] subspan. The payload carries only chunk ids
// (never content); content is read fresh here, and all questions for the batch
// are indexed in a single embedding BatchIndex call.
func (s *knowledgeService) processQuestionGenerationForChunks(
	ctx context.Context, payload types.QuestionGenerationPayload,
) (retErr error) {
	taskStartedAt := time.Now()
	retryCount, _ := asynq.GetRetryCount(ctx)
	maxRetry, _ := asynq.GetMaxRetry(ctx)

	batchIDs := payload.ChunkIDs
	exitStatus := "success"
	chunksInBatch := len(batchIDs)
	chunksProcessed := 0
	emptyChunks := 0
	llmCallEmpty := 0
	llmCallFailed := 0
	generatedQuestionsTotal := 0
	reusedQuestionChunks := 0
	indexEntriesPrepared := 0
	indexBatchSucceeded := false
	var sampleQuestion string
	var resolvedModelID string
	var qSpan *Span
	var qErr error
	// Suppresses the FinalizeSubtask drain when a newer attempt superseded
	// this run, so a stale task can't decrement the new attempt's counter.
	superseded := false

	ctx = context.WithValue(ctx, types.TenantIDContextKey, payload.TenantID)
	if payload.Language != "" {
		ctx = context.WithValue(ctx, types.LanguageContextKey, payload.Language)
	}

	// Drain the parent's enrichment counter on terminal exit. Keyed on the
	// value RETURNED to asynq (retErr), not qErr: some branches record a
	// span failure yet `return nil` (terminal, must drain). Declared first
	// so it runs LAST (after the stats/span defer below).
	defer func() {
		finalizeSubtaskDetached(ctx, s.repo, payload.KnowledgeID,
			fmt.Sprintf("question_batch[%d]", payload.BatchIndex),
			retErr, superseded, isTerminalTaskExit(ctx, retErr), payload.Attempt)
	}()
	defer func() {
		logger.Infof(ctx,
			"Question generation (batch) stats: knowledge=%s batch=%d "+
				"chunks(in_batch=%d,processed=%d,empty=%d,llm_empty=%d) llm_failed=%d retry=%d/%d "+
				"status=%s elapsed=%s generated_questions=%d index(entries=%d,succeeded=%v)",
			payload.KnowledgeID, payload.BatchIndex, chunksInBatch, chunksProcessed, emptyChunks,
			llmCallEmpty, llmCallFailed, retryCount, maxRetry, exitStatus,
			time.Since(taskStartedAt).Round(time.Millisecond),
			generatedQuestionsTotal, indexEntriesPrepared, indexBatchSucceeded,
		)
		if llmCallEmpty > 0 {
			// See the matching warning in processQuestionGenerationForKnowledge:
			// empty completions point at a completion budget spent on thinking.
			logger.Warnf(ctx,
				"Question generation (batch): %d model calls returned empty completions "+
					"(reasoning-style models can spend the completion budget on thinking even when disabled; "+
					"raise %s to give the reply room)",
				llmCallEmpty, generateQuestionsMaxTokensEnv)
		}
		if qSpan != nil {
			out := types.JSONMap{
				"status":                  exitStatus,
				"batch_index":             payload.BatchIndex,
				"chunks_in_batch":         chunksInBatch,
				"chunks_processed":        chunksProcessed,
				"empty_chunks":            emptyChunks,
				"llm_failed":              llmCallFailed,
				"questions_generated":     generatedQuestionsTotal,
				"questions_reused_chunks": reusedQuestionChunks,
				"index_entries_prepared":  indexEntriesPrepared,
				"index_batch_succeeded":   indexBatchSucceeded,
				"retry":                   retryCount,
				"max_retry":               maxRetry,
			}
			if resolvedModelID != "" {
				out["model_id"] = resolvedModelID
			}
			if sampleQuestion != "" {
				out["sample_question"] = sampleQuestion
			}
			if exitStatus != "success" || qErr != nil {
				msg := exitStatus
				if qErr != nil {
					msg = qErr.Error()
				}
				s.failPostprocessSubspan(ctx, qSpan, "QUESTION_FAILED", msg, qErr)
			} else {
				s.endPostprocessSubspan(ctx, qSpan, out)
			}
		}
	}()

	logger.Infof(ctx, "Processing question generation for knowledge=%s batch=%d chunks=%d",
		payload.KnowledgeID, payload.BatchIndex, chunksInBatch)

	// A newer attempt has superseded this one: skip before opening the span
	// so we don't read stale chunks and don't drain the new attempt.
	if attemptSuperseded(ctx, s.tracker(), payload.KnowledgeID, payload.Attempt) {
		superseded = true
		exitStatus = "superseded"
		logger.Infof(ctx, "question: attempt %d superseded for %s, skipping stale enrichment",
			payload.Attempt, payload.KnowledgeID)
		return nil
	}

	qSpan = s.beginQuestionBatchSubspan(ctx, payload.KnowledgeID, payload.Attempt,
		fmt.Sprintf("postprocess.question.batch[%d]", payload.BatchIndex),
		types.JSONMap{
			"batch_index":    payload.BatchIndex,
			"chunks":         chunksInBatch,
			"question_count": payload.QuestionCount,
			"language":       payload.Language,
		})

	if strings.TrimSpace(s.config.Conversation.GenerateQuestionsPrompt) == "" {
		exitStatus = "prompt_not_configured"
		logger.Errorf(ctx, "GenerateQuestionsPrompt is empty: configure conversation.generate_questions_prompt_id")
		qErr = fmt.Errorf("generate questions prompt not configured")
		return qErr
	}

	kb, err := s.kbService.GetKnowledgeBaseByID(ctx, payload.KnowledgeBaseID)
	if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
		exitStatus = "kb_not_found"
		return nil
	}
	if err != nil {
		exitStatus = "kb_read_failed"
		logger.Errorf(ctx, "Failed to get knowledge base: %v", err)
		qErr = err
		return err
	}

	knowledge, err := s.repo.GetKnowledgeByID(ctx, payload.TenantID, payload.KnowledgeID)
	if errors.Is(err, repository.ErrKnowledgeNotFound) {
		exitStatus = "knowledge_not_found"
		return nil
	}
	if err != nil {
		exitStatus = "knowledge_read_failed"
		logger.Errorf(ctx, "Failed to get knowledge: %v", err)
		qErr = err
		return err
	}
	// Short-circuit when the user cancelled parsing or the row is being
	// deleted — batched fan-out means we get this check for free on every
	// batch, so a cancel stops burning LLM quota on the remaining batches.
	if knowledge != nil {
		switch knowledge.ParseStatus {
		case types.ParseStatusCancelled, types.ParseStatusDeleting:
			exitStatus = "knowledge_" + knowledge.ParseStatus
			logger.Infof(ctx, "Question generation: knowledge aborted (%s), skipping batch %d",
				knowledge.ParseStatus, payload.BatchIndex)
			return nil
		}
	}

	processOverrides, _ := knowledge.ProcessOverrides()
	questionGenCfg := ResolveProcessConfig(kb, processOverrides).QuestionGenerationConfig
	if !questionGenCfg.Enabled {
		exitStatus = "question_generation_disabled"
		s.tracker().SkipSpan(ctx, qSpan, exitStatus)
		qSpan = nil // The deferred failure handler must not overwrite the skipped result.
		return nil
	}
	questionModelID, err := resolveQuestionGenerationModel(ctx, s.modelService, kb, processOverrides)
	if err != nil {
		exitStatus = "question_model_invalid"
		qErr = err
		return err
	}
	chatModel, err := s.modelService.GetChatModel(ctx, questionModelID)
	if err != nil {
		exitStatus = "get_chat_model_failed"
		logger.Errorf(ctx, "Failed to get chat model: %v", err)
		return fmt.Errorf("failed to get chat model: %w", err)
	}
	resolvedModelID = questionModelID

	embeddingModel, err := getEmbeddingModelForTenant(
		ctx, s.modelService, kb.EmbeddingModelID, kb.TenantID,
	)
	if err != nil {
		exitStatus = "get_embedding_model_failed"
		logger.Errorf(ctx, "Failed to get embedding model: %v", err)
		return fmt.Errorf("failed to get embedding model: %w", err)
	}

	tenantInfo, err := s.tenantRepo.GetTenantByID(ctx, payload.TenantID)
	if err != nil {
		exitStatus = "get_tenant_failed"
		logger.Errorf(ctx, "Failed to get tenant info: %v", err)
		return fmt.Errorf("failed to get tenant info: %w", err)
	}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenantInfo)

	retrieveEngine, err := retriever.CreateRetrieveEngineForKB(
		ctx, s.retrieveEngine, s.ownership, tenantInfo.ID, kb.VectorStoreID)
	if err != nil {
		exitStatus = "init_retrieve_engine_failed"
		logger.Errorf(ctx, "Failed to init retrieve engine: %v", err)
		return fmt.Errorf("failed to init retrieve engine: %w", err)
	}

	questionCount := questionGenerationLimit(questionGenCfg.QuestionCount)
	customInstructions := questionGenCfg.CustomInstructions

	// Fetch the batch chunks (in payload order) plus the two boundary
	// neighbors so we can rebuild the same surrounding context the legacy
	// loop used, all enriched with image OCR / caption info. A vanished
	// chunk degrades gracefully (skipped / empty context).
	ids := make([]string, len(batchIDs)+2)
	copy(ids, batchIDs)
	ids[len(batchIDs)], ids[len(batchIDs)+1] = payload.PrevChunkID, payload.NextChunkID
	chunks := make([]*types.Chunk, len(ids))
	infoIDs := make([]string, 0, len(ids))
	for i, id := range ids {
		if id == "" {
			continue
		}
		chunk, err := s.chunkRepo.GetChunkByID(ctx, payload.TenantID, id)
		if errors.Is(err, repository.ErrChunkNotFound) {
			continue
		}
		if err != nil {
			exitStatus, qErr = "chunk_read_failed", err
			return err
		}
		chunks[i] = chunk
		infoIDs = append(infoIDs, id)
	}
	batchChunks := chunks[:len(batchIDs)]
	prevChunk, nextChunk := chunks[len(batchIDs)], chunks[len(batchIDs)+1]
	imageInfoMap := searchutil.CollectImageInfoByChunkIDs(ctx, s.chunkRepo, payload.TenantID, infoIDs)
	enrich := func(c *types.Chunk) string {
		if c == nil {
			return ""
		}
		if info, ok := imageInfoMap[c.ID]; ok && info != "" {
			return searchutil.EnrichContentWithImageInfo(c.Content, info)
		}
		return c.Content
	}

	// neighborContent returns the context content for position i within the
	// batch: the in-batch neighbor when present, else the boundary chunk.
	prevContentAt := func(i int) string {
		if i > 0 {
			return enrich(batchChunks[i-1])
		}
		return enrich(prevChunk)
	}
	nextContentAt := func(i int) string {
		if i < len(batchChunks)-1 {
			return enrich(batchChunks[i+1])
		}
		return enrich(nextChunk)
	}

	reuseStoredQuestions := isTaskRedelivery(ctx)
	var indexInfoList []*types.IndexInfo
	for i, chunk := range batchChunks {
		if chunk == nil || strings.TrimSpace(chunk.Content) == "" {
			emptyChunks++
			continue
		}

		// An earlier run of this task already stored questions for the
		// chunk's current revision and then failed at indexing. Index those
		// instead of paying the LLM again; the IDs stay the same, so the
		// index write replaces whatever the failed run left behind.
		if reuseStoredQuestions {
			if stored := storedQuestionsForRevision(chunk); len(stored) > 0 {
				chunksProcessed++
				reusedQuestionChunks++
				generatedQuestionsTotal += len(stored)
				indexInfoList = appendQuestionIndexes(indexInfoList, knowledge, chunk.ID, stored)
				continue
			}
		}

		generationRevision := chunk.ContentRevision
		questions, gerr := s.generateQuestionsWithContext(
			ctx, chatModel, enrich(chunk), prevContentAt(i), nextContentAt(i), knowledge.Title, questionCount,
			customInstructions)
		if gerr != nil {
			llmCallFailed++
			logger.Warnf(ctx, "Failed to generate questions for chunk %s: %v", chunk.ID, gerr)
			continue
		}
		if len(questions) == 0 {
			llmCallEmpty++
			continue
		}
		latestChunk, latestErr := s.chunkRepo.GetChunkByID(ctx, payload.TenantID, chunk.ID)
		if latestErr != nil && !errors.Is(latestErr, repository.ErrChunkNotFound) {
			exitStatus, qErr = "chunk_read_failed", latestErr
			return latestErr
		}
		if latestChunk == nil || latestErr != nil || latestChunk.ContentRevision != generationRevision {
			logger.Infof(ctx, "Skipping stale generated questions for chunk %s (revision changed)", chunk.ID)
			continue
		}
		chunk = latestChunk
		chunksProcessed++
		generatedQuestionsTotal += len(questions)
		if sampleQuestion == "" {
			sampleQuestion = previewText(questions[0], 200)
		}

		meta := questionTaskMetadata(questions, chunk.ContentRevision)
		if err := chunk.SetDocumentMetadata(meta); err != nil {
			logger.Warnf(ctx, "Failed to set document metadata for chunk %s: %v", chunk.ID, err)
			continue
		}
		if err := s.chunkRepo.UpdateChunk(ctx, chunk); err != nil {
			logger.Warnf(ctx, "Failed to update chunk %s: %v", chunk.ID, err)
			continue
		}
		indexInfoList = appendQuestionIndexes(indexInfoList, knowledge, chunk.ID, meta.GeneratedQuestions)
	}

	indexEntriesPrepared = len(indexInfoList)
	if len(indexInfoList) > 0 {
		if err := retrieveEngine.BatchIndex(ctx, embeddingModel, indexInfoList); err != nil {
			exitStatus = "index_questions_failed"
			qErr = err
			logger.Errorf(ctx, "Failed to index generated questions for batch %d: %v", payload.BatchIndex, err)
			return stopRetryOnPermanentEmbedding(fmt.Errorf("failed to index questions: %w", err))
		}
		indexBatchSucceeded = true
		logger.Infof(ctx, "Indexed %d generated questions for knowledge=%s batch=%d",
			len(indexInfoList), payload.KnowledgeID, payload.BatchIndex)
	}
	return nil
}

// storedQuestionsForRevision returns the generated questions already stored on
// the chunk when they were produced from its current content revision, or nil
// when there are none or they belong to an older revision.
func storedQuestionsForRevision(chunk *types.Chunk) []types.GeneratedQuestion {
	metadata, err := chunk.DocumentMetadata()
	if err != nil || metadata == nil || metadata.GeneratedQuestionsRevision != chunk.ContentRevision {
		return nil
	}
	return metadata.GeneratedQuestions
}

func questionGenerationLimit(count int) int {
	if count <= 0 {
		return 3
	}
	return min(count, 10)
}

// Both asynchronous workers use the same question IDs for stored metadata
// and retrieval. Manual regeneration keeps its UUIDs and replaces the index.
func questionTaskMetadata(questions []string, revision int) *types.DocumentChunkMetadata {
	generated := make([]types.GeneratedQuestion, len(questions))
	for i, question := range questions {
		generated[i] = types.GeneratedQuestion{
			ID:              fmt.Sprintf("q%d", time.Now().UnixNano()+int64(i)),
			Question:        question,
			ContentRevision: &revision,
		}
	}
	return &types.DocumentChunkMetadata{
		GeneratedQuestions: generated, GeneratedQuestionsRevision: revision,
	}
}

func appendQuestionIndexes(
	dst []*types.IndexInfo, knowledge *types.Knowledge, chunkID string, questions []types.GeneratedQuestion,
) []*types.IndexInfo {
	for _, q := range questions {
		dst = append(dst, &types.IndexInfo{
			Content:         buildKnowledgeIndexContent(knowledge, q.Question),
			SourceID:        types.GeneratedQuestionSourceID(chunkID, q.ID),
			SourceType:      types.ChunkSourceType,
			ChunkID:         chunkID,
			KnowledgeID:     knowledge.ID,
			KnowledgeBaseID: knowledge.KnowledgeBaseID,
			IsEnabled:       true,
		})
	}
	return dst
}

const (
	// generateQuestionsDefaultMaxTokens is the per-chunk completion budget for
	// question generation. The reply itself is a handful of short lines, but
	// reasoning-style models can spend a small budget on thinking even when
	// thinking is disabled and come back with an empty completion (the same
	// failure mode the description path grew KNOWLEDGE_BASE_PROFILE_MAX_TOKENS
	// for, issue #4221) — so the default keeps headroom.
	generateQuestionsDefaultMaxTokens = 2048
	// generateQuestionsMaxTokensEnv lets operators raise (or lower) the budget
	// without a rebuild; invalid or non-positive values fall back to the
	// default so one bad variable cannot break question generation.
	generateQuestionsMaxTokensEnv = "GENERATE_QUESTIONS_MAX_TOKENS"
)

func generateQuestionsMaxTokens() int {
	if v := strings.TrimSpace(os.Getenv(generateQuestionsMaxTokensEnv)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return generateQuestionsDefaultMaxTokens
}

// generateQuestionsWithContext generates questions for a chunk with surrounding context
func (s *knowledgeService) generateQuestionsWithContext(ctx context.Context,
	chatModel chat.Chat, content, prevContent, nextContent, docName string, questionCount int,
	customInstructions string,
) ([]string, error) {
	if content == "" || questionCount <= 0 {
		return nil, nil
	}

	prompt := strings.TrimSpace(s.config.Conversation.GenerateQuestionsPrompt)
	if prompt == "" {
		return nil, fmt.Errorf("generate questions prompt not configured")
	}

	// Build context section
	var contextSection string
	if prevContent != "" || nextContent != "" {
		contextSection = "<surrounding_context>\n"
		if prevContent != "" {
			contextSection += fmt.Sprintf("<preceding_content>\n%s\n\n</preceding_content>\n\n", prevContent)
		}
		if nextContent != "" {
			contextSection += fmt.Sprintf("<following_content>\n%s\n\n</following_content>\n\n", nextContent)
		}
		contextSection += "</surrounding_context>\n\n"
	}

	langName := types.LanguageNameFromContext(ctx)
	prompt = types.RenderPromptPlaceholders(prompt, types.PlaceholderValues{
		"question_count": fmt.Sprintf("%d", questionCount),
		"content":        content,
		"context":        contextSection,
		"doc_name":       docName,
		"language":       langName,
	})
	prompt = types.AppendCustomPromptInstructions(prompt, customInstructions, "question_generation")

	thinking := false
	modelCtx := types.WithLLMCallMetadata(ctx, "question_generation", "")
	response, err := chatModel.Chat(modelCtx, []chat.Message{
		{
			Role:    "user",
			Content: prompt,
		},
	}, &chat.ChatOptions{
		Temperature: 0.7,
		MaxTokens:   generateQuestionsMaxTokens(),
		Thinking:    &thinking,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to generate questions: %w", err)
	}

	return parseGeneratedQuestions(response.Content, questionCount), nil
}

// generatedQuestionListMarker matches one leading numbered or bullet list
// marker (e.g. "1.", "1)", "1、", "-", "*", "•") so digits and dots that
// belong to the question itself (5G, 2024, 3D, 3.5, .NET) are preserved.
// "1." directly followed by a digit is a number like "3.5", not a marker; the
// group keeps that following character when the marker has no space.
var generatedQuestionListMarker = regexp.MustCompile(`^(?:\d+[.)、]\s+|\d+[)、]|\d+\.(\D)|[-*•]\s*)`)

// parseGeneratedQuestions drops inline <think> reasoning first: servers that
// ignore Thinking=false still emit it in content, and each reasoning line
// would otherwise be indexed as a question.
func parseGeneratedQuestions(content string, questionCount int) []string {
	lines := generatedQuestionLines(strings.TrimSpace(tools.StripThinkBlocks(content)))
	questions := make([]string, 0, questionCount)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		line = strings.TrimSpace(generatedQuestionListMarker.ReplaceAllString(line, "${1}"))
		if line != "" && len(line) > 5 {
			questions = append(questions, line)
			if len(questions) >= questionCount {
				break
			}
		}
	}
	return questions
}

// generatedQuestionLines accepts plain lists and JSON question completions.
// Structured metadata must not become indexed questions or chat starters.
func generatedQuestionLines(content string) []string {
	if header, body, ok := strings.Cut(content, "\n"); ok &&
		(strings.TrimSpace(header) == "```" || strings.EqualFold(strings.TrimSpace(header), "```json")) {
		content = strings.TrimSpace(strings.TrimSuffix(body, "```"))
	}
	if strings.HasPrefix(content, "{") || strings.HasPrefix(content, "[") {
		var value any
		if err := json.Unmarshal([]byte(content), &value); err == nil {
			if object, ok := value.(map[string]any); ok {
				value = object["questions"]
			}
			items, ok := value.([]any)
			if !ok {
				return nil
			}
			lines := make([]string, 0, len(items))
			for _, item := range items {
				if question, ok := item.(string); ok {
					lines = append(lines, question)
				}
			}
			return lines
		}
		// Do not turn incomplete JSON into individual question lines. Preserve
		// ordinary text such as "[RAG] How ..." and "{name} is used for ...".
		rest := strings.TrimSpace(content[1:])
		if rest == "" || strings.ContainsRune(`"{}[]`, rune(rest[0])) {
			return nil
		}
	}
	return strings.Split(content, "\n")
}

// RegenerateChunkQuestions synchronously refreshes Doc2Query-style auxiliary
// questions for the current chunk revision and atomically replaces their
// retrieval entries through updateChunkVector.
func (s *knowledgeService) RegenerateChunkQuestions(
	ctx context.Context, chunkID string,
) ([]types.GeneratedQuestion, error) {
	tenantID := types.MustTenantIDFromContext(ctx)
	chunk, err := s.chunkRepo.GetChunkByID(ctx, tenantID, chunkID)
	if err != nil {
		return nil, err
	}
	if chunk.ChunkType != types.ChunkTypeText {
		return nil, fmt.Errorf("questions can only be generated for text chunks")
	}
	generationRevision := chunk.ContentRevision
	knowledge, kb, err := loadKnowledgeWrite(ctx, s.repo, s.kbService, chunk.KnowledgeID)
	if err != nil {
		return nil, err
	}
	if knowledge.KnowledgeBaseID != chunk.KnowledgeBaseID || chunk.TenantID != knowledge.TenantID {
		return nil, werrors.NewForbiddenError("chunk does not belong to its knowledge document")
	}
	overrides, _ := knowledge.ProcessOverrides()
	questionModelID, err := resolveQuestionGenerationModel(ctx, s.modelService, kb, overrides)
	if err != nil {
		return nil, err
	}
	if questionModelID == "" {
		return nil, fmt.Errorf("a chat model is required for question generation")
	}
	chatModel, err := s.modelService.GetChatModel(ctx, questionModelID)
	if err != nil {
		return nil, err
	}
	resolveNeighbor := func(id string) string {
		if id == "" {
			return ""
		}
		neighbor, getErr := s.chunkRepo.GetChunkByID(ctx, tenantID, id)
		if getErr != nil || !sameChunkDocument(chunk, neighbor) {
			return ""
		}
		return neighbor.Content
	}
	config := ResolveProcessConfig(kb, overrides).QuestionGenerationConfig
	count := questionGenerationLimit(config.QuestionCount)
	questions, err := s.generateQuestionsWithContext(
		ctx, chatModel, chunk.Content, resolveNeighbor(chunk.PreChunkID),
		resolveNeighbor(chunk.NextChunkID), knowledge.Title, count, config.CustomInstructions,
	)
	if err != nil {
		return nil, err
	}
	latestChunk, err := s.chunkRepo.GetChunkByID(ctx, tenantID, chunkID)
	if err != nil {
		return nil, err
	}
	if latestChunk.ContentRevision != generationRevision {
		return nil, ErrChunkRevisionConflict
	}
	chunk = latestChunk
	generated := make([]types.GeneratedQuestion, 0, len(questions))
	questionRevision := chunk.ContentRevision
	for _, question := range questions {
		generated = append(generated, types.GeneratedQuestion{
			ID: uuid.NewString(), Question: question, ContentRevision: &questionRevision,
		})
	}
	meta := &types.DocumentChunkMetadata{
		GeneratedQuestions: generated, GeneratedQuestionsRevision: chunk.ContentRevision,
	}
	if err := chunk.SetDocumentMetadata(meta); err != nil {
		return nil, err
	}
	if err := s.chunkRepo.UpdateChunk(ctx, chunk); err != nil {
		return nil, err
	}
	if err := s.updateChunkVector(ctx, chunk.KnowledgeBaseID, []*types.Chunk{chunk}); err != nil {
		return nil, err
	}
	return generated, nil
}
