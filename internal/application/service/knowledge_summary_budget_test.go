package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestGetSummaryUsesDocumentSummaryBudget(t *testing.T) {
	tests := []struct {
		name    string
		summary *config.SummaryConfig
		want    int
	}{
		{
			name:    "default when summary config is absent",
			summary: nil,
			want:    4096,
		},
		{
			name:    "configured document summary budget",
			summary: &config.SummaryConfig{DocumentSummaryMaxCompletionTokens: 8192},
			want:    8192,
		},
		{
			name:    "QA completion limit does not apply to document summaries",
			summary: &config.SummaryConfig{MaxCompletionTokens: 1024},
			want:    4096,
		},
		{
			name: "document summary budget wins over QA completion limit",
			summary: &config.SummaryConfig{
				MaxCompletionTokens:                1024,
				DocumentSummaryMaxCompletionTokens: 6144,
			},
			want: 6144,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, model := newOptionsCaptureSummaryService(&config.ConversationConfig{
				GenerateSummaryPrompt: "Summarize the document.",
				Summary:               tt.summary,
			})
			model.response = &types.ChatResponse{
				Content: "The leave policy grants twenty days of annual leave to every employee.",
			}

			_, err := callOptionsCaptureSummary(t, service, model)
			require.NoError(t, err)
			require.NotNil(t, model.lastOptions)
			require.Equal(t, tt.want, model.lastOptions.MaxTokens)
		})
	}
}

func TestSummaryConfigFromConfigKeepsQACompletionLimit(t *testing.T) {
	got := summaryConfigFromConfig(&config.SummaryConfig{
		MaxCompletionTokens:                1024,
		DocumentSummaryMaxCompletionTokens: 4096,
	})
	require.Equal(t, 1024, got.MaxCompletionTokens)
}
