package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The document-summary request may only attach structured output when the
// active summary template declares the strict-JSON profile contract. The
// marker travels from prompt_templates/generate_summary.yaml through the
// template loader and backfillConversationDefaults into the resolved
// ConversationConfig; a template without the marker must leave it empty so
// response_format is never forced onto a free-form template.
func TestGenerateSummaryOutputFormatBackfill(t *testing.T) {
	dir := t.TempDir()
	templatesDir := filepath.Join(dir, "prompt_templates")
	require.NoError(t, os.MkdirAll(templatesDir, 0o755))

	templatesYAML := `templates:
  - id: "default_summary"
    name: "Document Profile"
    default: true
    output_format: "json"
    content: |
      Return strict JSON only: {"summary": "..."}
  - id: "custom_prose"
    name: "Custom Prose"
    content: |
      Summarize the document in prose.
`
	require.NoError(t, os.WriteFile(
		filepath.Join(templatesDir, "generate_summary.yaml"),
		[]byte(templatesYAML), 0o644,
	))

	templates, err := loadPromptTemplates(dir)
	require.NoError(t, err)
	require.NotNil(t, templates)

	cfg := &Config{
		PromptTemplates: templates,
		Conversation: &ConversationConfig{
			GenerateSummaryPromptID: "default_summary",
		},
	}
	backfillConversationDefaults(cfg)
	require.Equal(t, "json", cfg.Conversation.GenerateSummaryPromptOutputFormat)
	require.NotEmpty(t, cfg.Conversation.GenerateSummaryPrompt)

	// A template that does not declare a contract keeps the request
	// free-form: custom summary templates answer in prose on purpose.
	cfg.Conversation.GenerateSummaryPromptID = "custom_prose"
	cfg.Conversation.GenerateSummaryPrompt = ""
	cfg.Conversation.GenerateSummaryPromptOutputFormat = ""
	backfillConversationDefaults(cfg)
	require.Equal(t, "", cfg.Conversation.GenerateSummaryPromptOutputFormat)
	require.Equal(t, "Summarize the document in prose.\n", cfg.Conversation.GenerateSummaryPrompt)
}
