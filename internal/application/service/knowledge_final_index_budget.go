package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
)

// buildUpdatedChunkIndexInfos is the shared, mutation-free final text contract.
// Questions intentionally keep raw whitespace and do not inherit ContextHeader.
func buildUpdatedChunkIndexInfos(
	knowledge *types.Knowledge, chunk *types.Chunk, knowledgeType string,
) ([]*types.IndexInfo, error) {
	if !chunk.IsEnabled || chunk.ChunkType == types.ChunkTypeParentText {
		return nil, nil
	}
	infos := []*types.IndexInfo{{
		Content:  buildKnowledgeIndexContent(knowledge, chunk.EmbeddingContent()),
		SourceID: chunk.ID, SourceType: types.ChunkSourceType, ChunkID: chunk.ID,
		KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: chunk.KnowledgeBaseID,
		KnowledgeType: knowledgeType, IsEnabled: chunk.IsEnabled,
	}}
	meta, err := chunk.DocumentMetadata()
	if err != nil {
		return nil, err
	}
	if meta != nil {
		for _, q := range meta.GeneratedQuestions {
			if strings.TrimSpace(q.Question) == "" {
				continue
			}
			infos = append(infos, &types.IndexInfo{
				Content:    buildKnowledgeIndexContent(knowledge, q.Question),
				SourceID:   types.GeneratedQuestionSourceID(chunk.ID, q.ID),
				SourceType: types.ChunkSourceType, ChunkID: chunk.ID,
				KnowledgeID: chunk.KnowledgeID, KnowledgeBaseID: chunk.KnowledgeBaseID,
				KnowledgeType: knowledgeType, IsEnabled: true,
			})
		}
	}
	return infos, nil
}

// validateFinalIndexInfoBudget counts the already-built input, with title exactly
// once. The existing token_limit allowance is heuristic, not a model tokenizer.
func validateFinalIndexInfoBudget(infos []*types.IndexInfo, cfg chunker.SplitterConfig) error {
	budget := chunker.EmbeddingRuneBudget(cfg)
	for i, info := range infos {
		if err := retriever.ValidateEmbeddingInput(context.Background(), info.Content); err != nil {
			return fmt.Errorf("embedding input %d: %w", i, err)
		}
		if budget == 0 {
			continue
		}
		count := utf8.RuneCountInString(info.Content)
		if count > budget {
			return fmt.Errorf("embedding character allowance exceeded: "+
				"input=%d input_runes=%d budget_runes=%d; "+
				"source and required context retained; model tokenizer not verified", i, count, budget)
		}
	}
	return nil
}

func validateUpdatedChunkIndexBudget(
	knowledge *types.Knowledge, kb *types.KnowledgeBase, chunks []*types.Chunk,
) error {
	if !kb.NeedsEmbeddingModel() {
		return nil
	}
	overrides, err := knowledge.ProcessOverrides()
	if err != nil {
		return fmt.Errorf("invalid processing budget configuration: %w", err)
	}
	cfg := buildSplitterConfigFromChunking(ResolveProcessConfig(kb, overrides).ChunkingConfig)
	for _, chunk := range chunks {
		infos, err := buildUpdatedChunkIndexInfos(knowledge, chunk, kb.Type)
		if err != nil {
			return err
		}
		if err := validateFinalIndexInfoBudget(infos, cfg); err != nil {
			return err
		}
	}
	return nil
}

func cloneUpdatedChunkCandidate(chunk *types.Chunk) *types.Chunk {
	candidate := *chunk
	candidate.Metadata = append(types.JSON(nil), chunk.Metadata...)
	candidate.RelationChunks = append(types.JSON(nil), chunk.RelationChunks...)
	candidate.IndirectRelationChunks = append(types.JSON(nil), chunk.IndirectRelationChunks...)
	candidate.SourceLocators = append(types.SourceLocators(nil), chunk.SourceLocators...)
	for i := range candidate.SourceLocators {
		candidate.SourceLocators[i].BBox = append([]float64(nil), chunk.SourceLocators[i].BBox...)
	}
	return &candidate
}
