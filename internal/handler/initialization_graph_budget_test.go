package handler

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type graphBudgetChatBase interface{ chat.Chat }

type graphExampleBudgetChat struct {
	graphBudgetChatBase
	seen *chat.ChatOptions
}

func (c *graphExampleBudgetChat) Chat(
	_ context.Context, _ []chat.Message, options *chat.ChatOptions,
) (*types.ChatResponse, error) {
	c.seen = options
	return &types.ChatResponse{Content: "Example passage", FinishReason: "stop"}, nil
}

func TestFabriTextUsesConfiguredOutputBudget(t *testing.T) {
	h := &InitializationHandler{config: &config.Config{ExtractManager: &config.ExtractManagerConfig{
		FabriText: &config.FebriText{WithNoTag: "Generate an example", WithTag: "Generate for %s"},
	}}}
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 4096}, {"12000", 12000}, {"1", 1}, {"invalid", 4096}} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("GRAPH_EXAMPLE_TEXT_MAX_TOKENS", tc.value)
			model := &graphExampleBudgetChat{}
			text, err := h.fabriText(t.Context(), []string{"Author"}, model)
			require.NoError(t, err)
			require.Equal(t, "Example passage", text)
			require.Equal(t, tc.want, model.seen.MaxTokens)
			require.NotNil(t, model.seen.Thinking)
			require.False(t, *model.seen.Thinking)
		})
	}
}
