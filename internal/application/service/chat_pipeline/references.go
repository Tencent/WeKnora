package chatpipeline

import (
	"context"
	"strings"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
)

// prepareMessagesWithModelContext replaces positional retrieval IDs with
// request-local model handles. Persisted rendered_content remains unchanged;
// public citations are expanded only when the request setting enables them.
func prepareMessagesWithModelContext(
	ctx context.Context,
	chatManage *types.ChatManage,
) ([]chat.Message, *modelcontext.Registry) {
	citationsEnabled := chatManage == nil || chatManage.CitationsEnabled()
	registry := modelcontext.NewRegistry(citationsEnabled)
	if chatManage == nil {
		return nil, registry
	}
	messages := prepareMessagesWithHistory(chatManage)
	if len(messages) > 0 {
		messages[0].Content = strings.TrimRight(messages[0].Content, " \t\r\n") + registry.ProtocolPrompt()
	}
	if len(messages) == 0 {
		return messages, registry
	}
	if len(chatManage.MergeResult) == 0 {
		appendDataAnalysisFailureNote(messages, chatManage.DataAnalysisFailure)
		return messages, registry
	}

	ordered := expandCitationSources(orderedPipelineReferences(chatManage))
	knowledgeResults := make([]*types.SearchResult, 0, len(ordered))
	knowledgeRows := make([]map[string]interface{}, 0, len(ordered))
	webRows := make([]map[string]interface{}, 0)
	for _, result := range ordered {
		if result == nil {
			continue
		}
		if isPipelineWebReference(result) {
			webRows = append(webRows, map[string]interface{}{
				"url":          result.ID,
				"title":        firstPipelineTitle(result),
				"snippet":      result.Content,
				"published_at": result.Metadata["published_at"],
			})
			continue
		}
		knowledgeResults = append(knowledgeResults, result)
		row := map[string]interface{}{
			"chunk_id":          result.ID,
			"knowledge_id":      result.KnowledgeID,
			"knowledge_base_id": result.KnowledgeBaseID,
			"knowledge_title":   firstPipelineTitle(result),
			"chunk_index":       result.ChunkIndex,
			"chunk_type":        result.ChunkType,
			"content":           getEnrichedPassageForChat(ctx, result),
		}
		// The compact view replaces the original match="exact" context.
		// Only restore its priority if the selected FAQ itself survived expansion.
		if result.ChunkType == string(types.ChunkTypeFAQ) &&
			result.ID != "" && result.ID == chatManage.DirectAnswerFAQID {
			row["role"] = "direct_answer"
			messages[0].Content += "\n\n" +
				`Prefer the FAQ chunk with role="direct_answer" when it applies to the question. ` +
				"Check its conditions and explain any unresolved conflict with other sources."
		}
		knowledgeRows = append(knowledgeRows, row)
	}
	registry.RegisterSearchResults(knowledgeResults)
	var contextParts []string
	if len(knowledgeRows) > 0 {
		data := map[string]interface{}{
			"display_type": "search_results",
			"results":      knowledgeRows,
		}
		// The ranked filter chain (rerank → merge → FILTER_TOP_K) may have
		// dropped candidates before this view was built. Carry the recorded
		// pool and the number of knowledge passages actually rendered, so the
		// model context can say the passages are a subset without restating
		// the pool as a knowledge-base match count.
		if truncation := chatManage.Truncation; truncation != nil {
			data["retrieval_shown"] = len(knowledgeRows)
			data["retrieval_candidates"] = truncation.Candidates
		}
		contextParts = append(contextParts, registry.ModelToolResult(&types.ToolResult{
			Success: true,
			Data:    data,
		}))
	}
	if len(webRows) > 0 {
		contextParts = append(contextParts, registry.ModelToolResult(&types.ToolResult{
			Success: true,
			Data: map[string]interface{}{
				"display_type": "web_search_results",
				"results":      webRows,
			},
		}))
	}
	modelContexts := strings.Join(contextParts, "\n")
	if strings.TrimSpace(modelContexts) == "" {
		modelContexts = "Retrieved source bodies could not be verified. Do not cite or infer facts from " +
			"unavailable retrieval evidence."
	}

	last := len(messages) - 1
	replaced := false
	for _, index := range []int{0, last} {
		if chatManage.RenderedContexts != "" && strings.Contains(messages[index].Content, chatManage.RenderedContexts) {
			messages[index].Content = strings.ReplaceAll(messages[index].Content, chatManage.RenderedContexts, modelContexts)
			replaced = true
		}
	}
	if !replaced {
		messages[last].Content = modelContexts + "\n\n" + messages[last].Content
	}
	if chatManage.ChatModelSupportsVision && len(chatManage.ContextImages) > 0 {
		count := min(len(chatManage.ContextImageChunkIDs), len(chatManage.ContextImages))
		ids := chatManage.ContextImageChunkIDs[:count]
		messages[last].Content += registry.ImageSourcesNote(ids, len(chatManage.Images))
	}
	appendDataAnalysisFailureNote(messages, chatManage.DataAnalysisFailure)
	return messages, registry
}

func appendDataAnalysisFailureNote(messages []chat.Message, failure *types.DataAnalysisFailure) {
	if failure == nil || len(messages) == 0 {
		return
	}
	last := len(messages) - 1
	target := strings.TrimSpace(failure.FileName)
	if target == "" {
		target = "the tabular document"
	}
	reason := strings.TrimSpace(failure.Reason)
	if reason == "" {
		reason = "table analysis failed"
	}
	messages[last].Content += "\n\n[Data Analysis Notice: Automated table analysis on \"" + target +
		"\" failed (" + reason + "). Do not manually calculate or fabricate exact totals, aggregations, " +
		"or percentage shares from partial text excerpts; if answering the user's question requires exact " +
		"statistics over this table, explicitly state that structured data analysis failed.]"
}

func isPipelineWebReference(result *types.SearchResult) bool {
	if result == nil {
		return false
	}
	return strings.EqualFold(result.ChunkType, string(types.ChunkTypeWebSearch)) ||
		strings.EqualFold(result.KnowledgeSource, "web_search")
}

func orderedPipelineReferences(chatManage *types.ChatManage) []*types.SearchResult {
	if chatManage == nil {
		return nil
	}
	if !chatManage.FAQPriorityEnabled {
		return chatManage.MergeResult
	}
	ordered := make([]*types.SearchResult, 0, len(chatManage.MergeResult))
	for _, result := range chatManage.MergeResult {
		if result != nil && result.ChunkType == string(types.ChunkTypeFAQ) {
			ordered = append(ordered, result)
		}
	}
	for _, result := range chatManage.MergeResult {
		if result != nil && result.ChunkType != string(types.ChunkTypeFAQ) {
			ordered = append(ordered, result)
		}
	}
	return ordered
}

func firstPipelineTitle(result *types.SearchResult) string {
	if result == nil {
		return ""
	}
	if result.KnowledgeTitle != "" {
		return result.KnowledgeTitle
	}
	return result.KnowledgeFilename
}

// reportModelContextLeaks logs any durable identifier that survived encoding
// so the producing prompt or tool can be fixed; see modelcontext/leaks.go.
func reportModelContextLeaks(
	ctx context.Context, scope string, registry *modelcontext.Registry, messages []chat.Message,
) {
	leaks := registry.LeakedIdentifiers(messages)
	if len(leaks) == 0 {
		return
	}
	logger.Warnf(ctx, "[%s][ModelContext] %d message field(s) carry raw identifiers after encoding: %s",
		scope, len(leaks), modelcontext.SummarizeLeaks(leaks))
}
