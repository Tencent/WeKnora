package anthropicmessages

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/stretchr/testify/assert"
)

func TestBuildRequestBody_ExplicitZeroTemperature(t *testing.T) {
	c := newClient(t, "https://api.anthropic.com/v1", func(cfg *Config) {
		cfg.Reasoning = false
	})
	msgs := []api.Message{{Role: "user", Content: "hi"}}

	out := bodyJSON(t, c, msgs, &api.Options{Temperature: 0, TemperatureSet: true}, false)
	temp, ok := out["temperature"]
	assert.True(t, ok, "explicit Temperature: 0 with TemperatureSet must be sent")
	assert.Equal(t, 0.0, temp)

	outUnset := bodyJSON(t, c, msgs, &api.Options{}, false)
	_, ok = outUnset["temperature"]
	assert.False(t, ok, "unset zero-value Options must omit temperature")
}
