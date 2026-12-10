package service

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
)

// Knowledge-base summary requirements are appended to the rendered system
// prompt, never substituted for it. A knowledge base without them leaves the
// template byte-for-byte unchanged, and a nil knowledge base is not a panic.
func TestGetSummaryAppendsKnowledgeBaseInstructions(t *testing.T) {
	const template = "Summarize the document."
	const instructions = "Highlight every compliance risk."
	body := "The leave policy grants twenty days of annual leave to every employee."

	tests := []struct {
		name string
		kb   *types.KnowledgeBase
	}{
		{name: "no knowledge base", kb: nil},
		{name: "knowledge base without summary config", kb: &types.KnowledgeBase{}},
		{name: "knowledge base with instructions", kb: &types.KnowledgeBase{
			SummaryConfig: &types.KnowledgeBaseSummaryConfig{CustomInstructions: instructions},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &knowledgeService{
				config: &config.Config{Conversation: &config.ConversationConfig{
					GenerateSummaryPrompt: template,
				}},
				chunkRepo: summaryImageInfoChunkRepo{},
			}
			model := &summaryContentCaptureChat{}
			_, err := service.getSummary(
				context.Background(),
				model,
				&types.Knowledge{ID: "knowledge-1"},
				tt.kb,
				[]*types.Chunk{{
					ID: "first", Content: body, ChunkIndex: 0,
					StartAt: 0, EndAt: len([]rune(body)),
				}},
			)
			require.NoError(t, err)
			require.Len(t, model.messages, 2)
			systemPrompt := model.messages[0].Content

			if tt.kb == nil || tt.kb.SummaryConfig == nil {
				require.Equal(t, template, systemPrompt,
					"without instructions the system prompt is the template alone")
				return
			}
			require.True(t, strings.HasPrefix(systemPrompt, template),
				"the template stays the prefix, the instructions are appended: %q", systemPrompt)
			require.Contains(t, systemPrompt, "<document_summary_business_instructions>")
			require.Contains(t, systemPrompt, "</document_summary_business_instructions>")
			require.Contains(t, systemPrompt, instructions)
		})
	}
}
