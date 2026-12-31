package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWikiPromptExpectsJSON locks the split between the wiki passes whose
// answer is a JSON object (and may therefore request structured output) and
// the passes that answer with markdown prose, which must keep free-form
// output.
func TestWikiPromptExpectsJSON(t *testing.T) {
	for _, purpose := range []string{
		"wiki_knowledge_extract",
		"wiki_candidate_slug",
		"wiki_chunk_citation",
		"wiki_deduplication",
		"wiki_taxonomy_plan",
	} {
		assert.True(t, wikiPromptExpectsJSON(purpose), purpose)
	}
	for _, purpose := range []string{
		"wiki_page_modify",
		"wiki_summary",
		"wiki_summary_segment",
		"wiki_summary_merge",
		"wiki_index_intro",
		"wiki_generation",
		"",
	} {
		assert.False(t, wikiPromptExpectsJSON(purpose), purpose)
	}
}

// TestGenerateWithTemplateSetsFormatForJSONPasses verifies the structured
// output request only reaches the JSON-contract wiki passes.
func TestGenerateWithTemplateSetsFormatForJSONPasses(t *testing.T) {
	tests := []struct {
		name        string
		promptTpl   string
		response    string
		wantFormat  bool
		wantPurpose string
	}{
		{
			name:        "knowledge extract requests JSON output",
			promptTpl:   agent.WikiKnowledgeExtractPrompt,
			response:    `{"entities": [], "concepts": []}`,
			wantFormat:  true,
			wantPurpose: "wiki_knowledge_extract",
		},
		{
			name:        "candidate slug requests JSON output",
			promptTpl:   agent.WikiCandidateSlugPrompt,
			response:    `{"entities": [], "concepts": []}`,
			wantFormat:  true,
			wantPurpose: "wiki_candidate_slug",
		},
		{
			name:        "chunk citation requests JSON output",
			promptTpl:   agent.WikiChunkCitationPrompt,
			response:    `{"citations": {}}`,
			wantFormat:  true,
			wantPurpose: "wiki_chunk_citation",
		},
		{
			name:        "deduplication requests JSON output",
			promptTpl:   agent.WikiDeduplicationPrompt,
			response:    `{"merges": {}}`,
			wantFormat:  true,
			wantPurpose: "wiki_deduplication",
		},
		{
			name:        "taxonomy plan requests JSON output",
			promptTpl:   agent.WikiTaxonomyPlanPrompt,
			response:    `{"paths": []}`,
			wantFormat:  true,
			wantPurpose: "wiki_taxonomy_plan",
		},
		{
			name:        "page modify keeps free-form output",
			promptTpl:   agent.WikiPageModifyUserPrompt,
			response:    "# Page\n\nprose rewrite",
			wantFormat:  false,
			wantPurpose: "wiki_page_modify",
		},
		{
			name:        "index intro keeps free-form output",
			promptTpl:   agent.WikiIndexIntroPrompt,
			response:    "intro prose",
			wantFormat:  false,
			wantPurpose: "wiki_index_intro",
		},
	}

	service := &wikiIngestService{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			model := &templateCaptureChatModel{response: tt.response}
			_, err := service.generateWithTemplate(
				context.Background(), model, tt.promptTpl,
				map[string]string{"Content": "doc body"},
			)
			require.NoError(t, err)
			assert.Equal(t, tt.wantPurpose, model.purpose)
			if tt.wantFormat {
				require.NotNil(t, model.options.Format, "JSON pass must set Format")
				assert.True(t, json.Valid(model.options.Format))
			} else {
				assert.Nil(t, model.options.Format, "markdown pass must not set Format")
			}
			assert.Equal(t, false, *model.options.Thinking)
		})
	}
}

// TestCleanLLMJSONRepairsUnescapedQuotes covers the Tencent/WeKnora#7070 wiki
// failure shape: an extraction reply whose string values contain unescaped
// ASCII quotes must be repaired into parseable JSON, and valid replies must
// pass through unchanged.
func TestCleanLLMJSONRepairsUnescapedQuotes(t *testing.T) {
	broken := `{"entities": [{"name": "医保"智能审核"开关", "slug": "yibao-switch", ` +
		`"aliases": ["审核开关"], "description": "通过"HIS系统"下发参数", "details": ""}], "concepts": []}`

	cleaned := cleanLLMJSON(broken)
	var parsed combinedExtraction
	require.NoErrorf(t, json.Unmarshal([]byte(cleaned), &parsed), "cleaned: %q", cleaned)
	require.Len(t, parsed.Entities, 1)
	assert.Equal(t, `医保"智能审核"开关`, parsed.Entities[0].Name)
	assert.Equal(t, `通过"HIS系统"下发参数`, parsed.Entities[0].Description)

	// Valid replies (including escaped quotes and raw control characters the
	// sanitizer handles) are not altered by the repair pass.
	valid := "{\"entities\": [{\"name\": \"a \\\"q\\\" b\", \"slug\": \"s\", \"aliases\": []," +
		" \"description\": \"d\", \"details\": \"\"}], \"concepts\": []}"
	assert.Equal(t, sanitizeJSONString(valid), cleanLLMJSON(valid))

	// Fenced replies are unwrapped before the repair.
	fenced := "```json\n" + broken + "\n```"
	var fencedParsed combinedExtraction
	require.NoErrorf(t, json.Unmarshal([]byte(cleanLLMJSON(fenced)), &fencedParsed),
		"cleaned: %q", cleanLLMJSON(fenced))
	assert.Equal(t, `医保"智能审核"开关`, fencedParsed.Entities[0].Name)

	// Quote damage PLUS a raw newline recovers in two layers: the repair
	// fixes the string boundaries, then the sanitizer escapes the newline
	// inside the (now real) string span. The value keeps both the quotes
	// and the newline.
	mixed := "{\"entities\": [{\"name\": \"医保\"审核\"\n开关\"}], \"concepts\": []}"
	var mixedParsed combinedExtraction
	require.NoErrorf(t, json.Unmarshal([]byte(cleanLLMJSON(mixed)), &mixedParsed), "cleaned: %q", cleanLLMJSON(mixed))
	require.Len(t, mixedParsed.Entities, 1)
	assert.Equal(t, "医保\"审核\"\n开关", mixedParsed.Entities[0].Name)
}
