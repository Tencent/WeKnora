package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type graphChatBase interface{ chat.Chat }

type budgetGraphChat struct {
	graphChatBase
	seen *chat.ChatOptions
}

func (c *budgetGraphChat) Chat(
	_ context.Context, _ []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	c.seen = options
	if options.MaxTokens < 10000 {
		return &types.ChatResponse{Content: "Preparing the entity list", FinishReason: "length"}, nil
	}
	return &types.ChatResponse{
		Content: `[{"entity":"Alice","entity_attributes":["person"]}]`, FinishReason: "stop",
	}, nil
}

func TestGraphExtractionUsesConfiguredOutputBudget(t *testing.T) {
	t.Setenv("GRAPH_ENTITY_EXTRACTION_MAX_TOKENS", "16384")
	model := &budgetGraphChat{}
	extractor := NewExtractor(model, &types.PromptTemplateStructured{Description: "extract"})
	graph, err := extractor.Extract(t.Context(), "Alice is a person")
	require.NoError(t, err, "the operator's larger budget must reach the model instead of the hardcoded cap")
	require.Len(t, graph.Node, 1)
	require.Equal(t, 16384, model.seen.MaxTokens)
	require.NotNil(t, model.seen.Thinking)
	require.False(t, *model.seen.Thinking)
}

func TestGraphTokenBudgetFallbacksAndIsolation(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  int
	}{
		{"", 8192},
		{" ", 8192},
		{"0", 8192},
		{"-1", 8192},
		{"1.5", 8192},
		{"invalid", 8192},
		{"184467440737095516160", 8192},
		{"1", 1},
		{" 16384 ", 16384},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("GRAPH_ENTITY_EXTRACTION_MAX_TOKENS", tc.value)
			t.Setenv("GRAPH_EXAMPLE_TEXT_MAX_TOKENS", "2048")
			extractor := NewExtractor(nil, nil)
			require.Equal(t, tc.want, extractor.chatOpt.MaxTokens)
			require.Equal(t, 2048, GraphExampleTextMaxTokens(), "example budget must be independent")
		})
	}
	for _, value := range []string{"", " ", "0", "-1", "invalid", "1.5", "184467440737095516160"} {
		t.Run("example="+value, func(t *testing.T) {
			t.Setenv("GRAPH_EXAMPLE_TEXT_MAX_TOKENS", value)
			require.Equal(t, 4096, GraphExampleTextMaxTokens())
		})
	}
}
