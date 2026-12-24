package service

import (
	"context"
	"fmt"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type formatRejectingModel struct {
	optionsCaptureSummaryChat
	formats      []bool
	rejection    error
	alwaysReject bool
}

func (m *formatRejectingModel) Chat(
	_ context.Context, _ []chat.Message, opts *chat.ChatOptions,
) (*types.ChatResponse, error) {
	m.formats = append(m.formats, len(opts.Format) > 0)
	if m.alwaysReject || len(opts.Format) > 0 {
		return nil, fmt.Errorf("create chat completion: %w", m.rejection)
	}
	return &types.ChatResponse{Content: `{"summary":"ok","entities":[],"concepts":[]}`}, nil
}

func TestPostprocessJSONFallback(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       int
		body         string
		alwaysReject bool
		want         []bool
	}{
		{
			"unsupported", 400,
			`{"error":{"param":"response_format","code":"unsupported_parameter"}}`, false,
			[]bool{true, false},
		},
		{"unavailable", 422, "response_format is not supported by this model", false, []bool{true, false}},
		{"only once", 400, "Unsupported parameter: response_format", true, []bool{true, false}},
		{"invalid input", 400, "invalid response_format schema", true, []bool{true}},
		{"different option", 400, "Unsupported parameter: temperature", true, []bool{true}},
		{"unauthorized", 401, "unsupported response_format", true, []bool{true}},
	} {
		for _, purpose := range []string{"summary", "wiki"} {
			t.Run(purpose+"/"+tc.name, func(t *testing.T) {
				m := &formatRejectingModel{
					rejection:    &api.HTTPError{StatusCode: tc.status, Body: tc.body},
					alwaysReject: tc.alwaysReject,
				}
				var err error
				if purpose == "summary" {
					svc, _ := newOptionsCaptureSummaryService(&config.ConversationConfig{
						GenerateSummaryPrompt: "Return JSON", GenerateSummaryPromptOutputFormat: "json",
					})
					_, err = callOptionsCaptureSummary(t, svc, m)
				} else {
					_, err = (&wikiIngestService{}).generateWithTemplate(
						context.Background(), m, agent.WikiKnowledgeExtractPrompt, map[string]string{"Content": "body"},
					)
				}
				require.Equal(t, tc.want, m.formats)
				if tc.alwaysReject {
					require.ErrorIs(t, err, m.rejection)
				} else {
					require.NoError(t, err)
				}
			})
		}
	}
}

func TestPostprocessJSONRejectsMissingArraySeparator(t *testing.T) {
	_, err := parseDocumentSummaryOutput(`{"summary":"正常","topics":["医保" "审核"]}`)
	require.ErrorIs(t, err, errSummaryOutputNotParsable)
	raw := `{"citations":{"entity/x":["c001" "c002"]}}`
	require.False(t, validWikiMapStep("wiki_chunk_citation", wikiTemplateResult{Content: raw}))
}
