package service

import (
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/infrastructure/chunker"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestParsedEmbeddingBudgetPreservesParserRowsAndCountsExactTitle(t *testing.T) {
	rows := []types.ParsedChunk{
		{Content: "Sheet1 row 2 ID=00123 Date=2026-12-03 Rate=12.50%", ContextHeader: "ID Date Rate", Seq: 0},
	}
	before := rows[0]
	cfg := chunker.SplitterConfig{TokenLimit: 60, Languages: []string{chunker.LangEnglish}}
	require.NoError(t, validateParsedEmbeddingBudget(rows, cfg))
	cfg.EmbeddingPrefix = buildKnowledgeIndexContent(&types.Knowledge{Title: strings.Repeat("标题", 150)}, "")
	err := validateParsedEmbeddingBudget(rows, cfg)
	require.ErrorContains(t, err, "source and required context retained")
	require.NotContains(t, err.Error(), "00123")
	require.Equal(t, before, rows[0], "PRESERVE_PARSER_CHUNKS rows must not be rewritten")
	cfg.TokenLimit = 0
	require.NoError(t, validateParsedEmbeddingBudget(rows, cfg), "legacy configuration stays compatible")
}
