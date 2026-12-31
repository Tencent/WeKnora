package agent

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/anthropicmessages"
	"github.com/Tencent/WeKnora/internal/models/api/googlegenai"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/api/openairesponses"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentTemperatureZero_SentToAllAdapters(t *testing.T) {
	model := &mockChat{
		responses: []mockResponse{
			{chunks: []types.StreamResponse{{
				ResponseType: types.ResponseTypeAnswer,
				Content:      "ok",
				FinishReason: "stop",
				Done:         true,
			}}},
			{chunks: []types.StreamResponse{{
				ResponseType: types.ResponseTypeAnswer,
				Content:      "final",
				FinishReason: "stop",
				Done:         true,
			}}},
		},
	}
	engine := newTestEngine(t, model)
	engine.config.Temperature = 0

	msgs := []chat.Message{
		{Role: "user", Content: "hi"},
	}

	_, err := engine.streamThinkingToEventBus(context.Background(), msgs, nil, 0, "sess-1")
	require.NoError(t, err)

	err = engine.streamFinalAnswerToEventBus(context.Background(), "hi", &types.AgentState{}, "sess-1", msgs)
	require.NoError(t, err)

	require.Len(t, model.opts, 2)

	oaiComp := openaicompletions.New(openaicompletions.Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", ModelID: "m1"},
		Settings: api.DefaultOpenAICompletions(),
	})
	oaiResp := openairesponses.New(openairesponses.Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", ModelID: "m1"},
		Settings: api.DefaultOpenAIResponses(),
	})
	anth := anthropicmessages.New(anthropicmessages.Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.anthropic.com/v1", Model: "claude-sonnet-4-5", ModelID: "m1"},
		Settings: api.DefaultAnthropicMessages(),
	})
	gem := googlegenai.New(googlegenai.Config{
		Endpoint: api.Endpoint{
			BaseURL: "https://generativelanguage.googleapis.com/v1beta",
			Model:   "gemini-2.5-pro",
			ModelID: "m1",
		},
		Settings: api.DefaultGoogleGenerativeAI(),
	})

	for i, phase := range []string{"think", "finalize"} {
		opts := model.opts[i]

		body, err := oaiComp.BuildRequestBody(msgs, opts, true)
		require.NoError(t, err, phase)
		temp, ok := body["temperature"]
		assert.True(t, ok, "%s: openaicompletions must include temperature=0", phase)
		assert.Equal(t, 0.0, temp, "%s: openaicompletions temperature", phase)

		body, err = oaiResp.BuildRequestBody(msgs, opts, true)
		require.NoError(t, err, phase)
		temp, ok = body["temperature"]
		assert.True(t, ok, "%s: openairesponses must include temperature=0", phase)
		assert.Equal(t, 0.0, temp, "%s: openairesponses temperature", phase)

		body, err = anth.BuildRequestBody(msgs, opts, true)
		require.NoError(t, err, phase)
		temp, ok = body["temperature"]
		assert.True(t, ok, "%s: anthropicmessages must include temperature=0", phase)
		assert.Equal(t, 0.0, temp, "%s: anthropicmessages temperature", phase)

		body, err = gem.BuildRequestBody(msgs, opts, true)
		require.NoError(t, err, phase)
		gen, ok := body["generationConfig"].(map[string]any)
		require.True(t, ok, "%s: googlegenai must include generationConfig", phase)
		temp, ok = gen["temperature"]
		assert.True(t, ok, "%s: googlegenai must include temperature=0", phase)
		assert.Equal(t, 0.0, temp, "%s: googlegenai temperature", phase)
	}
}
