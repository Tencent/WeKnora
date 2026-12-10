package openaicompletions

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildRequestBody_ExplicitZeroTemperature(t *testing.T) {
	c := New(Config{
		Endpoint: api.Endpoint{BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", ModelID: "m1"},
		Settings: api.DefaultOpenAICompletions(),
	})
	msgs := []api.Message{{Role: "user", Content: "hi"}}

	body, err := c.BuildRequestBody(msgs, &api.Options{Temperature: 0, TemperatureSet: true}, false)
	require.NoError(t, err)
	temp, ok := body["temperature"]
	assert.True(t, ok, "explicit Temperature: 0 with TemperatureSet must be sent")
	assert.Equal(t, 0.0, temp)

	bodyUnset, err := c.BuildRequestBody(msgs, &api.Options{}, false)
	require.NoError(t, err)
	_, ok = bodyUnset["temperature"]
	assert.False(t, ok, "unset zero-value Options must omit temperature")
}
