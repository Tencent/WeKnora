package service

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// optionsCaptureSummaryChat records the ChatOptions getSummary handed to the
// model so a test can assert the response_format contract without wiring a
// real provider, and replays one fixed provider response.
type optionsCaptureSummaryChat struct {
	lastOptions *chat.ChatOptions
	response    *types.ChatResponse
}

func (m *optionsCaptureSummaryChat) Chat(
	_ context.Context,
	_ []chat.Message,
	opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	m.lastOptions = opts
	return m.response, nil
}

func (m *optionsCaptureSummaryChat) ChatStream(
	context.Context,
	[]chat.Message,
	*chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	return nil, nil
}

func (m *optionsCaptureSummaryChat) GetModelName() string { return "summary-options" }
func (m *optionsCaptureSummaryChat) GetModelID() string   { return "summary-options" }

func newOptionsCaptureSummaryService(
	conversation *config.ConversationConfig,
) (*knowledgeService, *optionsCaptureSummaryChat) {
	service := &knowledgeService{
		config:    &config.Config{Conversation: conversation},
		chunkRepo: summaryImageInfoChunkRepo{},
	}
	return service, &optionsCaptureSummaryChat{}
}

func callOptionsCaptureSummary(
	t *testing.T,
	service *knowledgeService,
	model *optionsCaptureSummaryChat,
) (*documentSummaryResult, error) {
	t.Helper()
	body := "The leave policy grants twenty days of annual leave to every employee."
	return service.getSummary(
		context.Background(),
		model,
		&types.Knowledge{ID: "knowledge-1"},
		[]*types.Chunk{{
			ID: "first", Content: body, ChunkIndex: 0,
			StartAt: 0, EndAt: len([]rune(body)),
		}},
	)
}

// A custom plain-text summary template answers in prose on purpose
// (parseDocumentSummaryOutput keeps that legacy fallback), so getSummary must
// leave the request free-form: providers that validate response_format would
// hard-fail a prompt without "json" in it, and guided decoding would trap the
// prose template into JSON-only replies.
func TestGetSummaryCustomPlainTextTemplateKeepsRequestFreeForm(t *testing.T) {
	service, model := newOptionsCaptureSummaryService(&config.ConversationConfig{
		GenerateSummaryPrompt: "Summarize the document.",
	})
	plain := "This document explains the leave policy and the twenty days of annual leave."
	model.response = &types.ChatResponse{Content: plain}

	result, err := callOptionsCaptureSummary(t, service, model)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, plain, result.Summary)
	require.Nil(t, result.Profile)
	require.NotNil(t, model.lastOptions)
	require.Nil(t, model.lastOptions.Format, "a custom plain-text template must not request structured output")
}

// The built-in strict-JSON profile contract (template output_format "json",
// resolved by config backfill) is the case structured output is for: the
// request must carry the documentProfileOutput schema.
func TestGetSummaryJSONContractTemplateRequestsStructuredOutput(t *testing.T) {
	service, model := newOptionsCaptureSummaryService(&config.ConversationConfig{
		GenerateSummaryPrompt:             "Profile the document as strict JSON.",
		GenerateSummaryPromptOutputFormat: "json",
	})
	model.response = &types.ChatResponse{Content: `{"summary": "Leave policy overview.", "gist": "leave policy",` +
		` "topics": ["leave"], "doc_type": "policy", "typical_question": "How many leave days?"}`}

	result, err := callOptionsCaptureSummary(t, service, model)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, "Leave policy overview.", result.Summary)
	require.NotNil(t, result.Profile)
	require.NotNil(t, model.lastOptions)
	require.NotEmpty(t, model.lastOptions.Format, "the JSON contract template must request structured output")
	require.True(t, json.Valid(model.lastOptions.Format))
	assert.Contains(t, string(model.lastOptions.Format), "summary")
}

// The quote repair must also hold on the free-form request path: providers
// without response_format support ignore the option either way, and a model
// behind a custom template can still answer in broken JSON (the
// Tencent/WeKnora#7070 shape). The repair then recovers the reply without any
// structured-output request having been sent.
func TestGetSummaryRepairsUnescapedQuotesOnFreeFormRequest(t *testing.T) {
	service, model := newOptionsCaptureSummaryService(&config.ConversationConfig{
		GenerateSummaryPrompt: "Summarize the document.",
	})
	model.response = &types.ChatResponse{Content: `{"summary": "介绍"参数分发"模块。", "gist": "参数分发",` +
		` "topics": ["参数管理"], "doc_type": "manual", "typical_question": "什么是"参数分发"？"}`}

	result, err := callOptionsCaptureSummary(t, service, model)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, `介绍"参数分发"模块。`, result.Summary)
	require.NotNil(t, result.Profile)
	require.NotNil(t, model.lastOptions)
	require.Nil(t, model.lastOptions.Format)
}
