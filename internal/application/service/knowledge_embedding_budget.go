package service

import (
	"fmt"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
)

// validateParsedEmbeddingBudget checks preserved parser chunks without running
// the generic splitter over rows or changing source locators. The exact prefix
// must match the caller's indexing path, including title separators.
func validateParsedEmbeddingBudget(chunks []types.ParsedChunk, cfg chunker.SplitterConfig) error {
	if chunker.EmbeddingRuneBudget(cfg) == 0 {
		return nil
	}
	for _, c := range chunks {
		// ParsedChunk and chunker.Chunk share the same embedding text contract.
		candidate := chunker.Chunk{Content: c.Content, ContextHeader: c.ContextHeader, Seq: c.Seq}
		if violations := chunker.CheckEmbeddingBudget([]chunker.Chunk{candidate}, cfg); len(violations) > 0 {
			v := violations[0]
			return fmt.Errorf("embedding character allowance exceeded: chunk=%d input_runes=%d budget_runes=%d; "+
				"source and required context retained; increase token_limit or select a compatible parser row budget; "+
				"model tokenizer not verified", v.Seq, v.InputRunes, v.BudgetRunes)
		}
	}
	return nil
}
