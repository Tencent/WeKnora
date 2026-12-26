package chatpipeline

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/api/openaicompletions"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type stubTempModelService struct {
	interfaces.ModelService
}

func (s *stubTempModelService) GetChatModel(context.Context, string) (chat.Chat, error) {
	return nil, nil
}

func TestPrepareChatModelTemperaturePresence(t *testing.T) {
	client := openaicompletions.New(openaicompletions.Config{
		Endpoint: api.Endpoint{Model: "gpt-4o"},
		Settings: api.OpenAICompletionsSettings{SupportsTemperature: true},
	})
	msgs := []api.Message{{Role: "user", Content: "hi"}}

	t.Run("explicit zero temperature is preserved in wire body", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				ChatModelID: "m1",
				SummaryConfig: types.SummaryConfig{
					Temperature:    0,
					TemperatureSet: true,
				},
			},
		}
		_, opt, err := prepareChatModel(context.Background(), &stubTempModelService{}, cm)
		require.NoError(t, err)
		require.Equal(t, 0.0, opt.Temperature)
		require.True(t, opt.TemperatureSet)

		body, err := client.BuildRequestBody(msgs, opt, false)
		require.NoError(t, err)
		temp, ok := body["temperature"]
		require.True(t, ok, "explicit temperature=0 must be present in wire body")
		require.Equal(t, 0.0, temp)
	})

	t.Run("omitted summary temperature stays omitted in wire body", func(t *testing.T) {
		cm := &types.ChatManage{
			PipelineRequest: types.PipelineRequest{
				ChatModelID:   "m1",
				SummaryConfig: types.SummaryConfig{},
			},
		}
		_, opt, err := prepareChatModel(context.Background(), &stubTempModelService{}, cm)
		require.NoError(t, err)
		require.Equal(t, 0.0, opt.Temperature)
		require.False(t, opt.TemperatureSet)

		body, err := client.BuildRequestBody(msgs, opt, false)
		require.NoError(t, err)
		_, ok := body["temperature"]
		require.False(t, ok, "unset summary temperature must stay omitted in wire body")
	})
}
