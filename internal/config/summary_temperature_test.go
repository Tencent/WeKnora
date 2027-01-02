package config

import (
	"strings"
	"testing"

	"github.com/go-viper/mapstructure/v2"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestSummaryConfigTemperatureYAMLPresence(t *testing.T) {
	decode := func(t *testing.T, yamlText string) Config {
		t.Helper()
		v := viper.New()
		v.SetConfigType("yaml")
		require.NoError(t, v.ReadConfig(strings.NewReader(yamlText)))
		var cfg Config
		require.NoError(t, v.Unmarshal(&cfg, func(dc *mapstructure.DecoderConfig) {
			dc.TagName = "yaml"
		}))
		return cfg
	}

	t.Run("omitted temperature stays nil", func(t *testing.T) {
		cfg := decode(t, `conversation:
  summary:
    top_p: 0.9
`)
		require.NotNil(t, cfg.Conversation)
		require.NotNil(t, cfg.Conversation.Summary)
		require.Nil(t, cfg.Conversation.Summary.Temperature)
	})

	t.Run("explicit zero temperature is preserved", func(t *testing.T) {
		cfg := decode(t, `conversation:
  summary:
    temperature: 0
`)
		require.NotNil(t, cfg.Conversation)
		require.NotNil(t, cfg.Conversation.Summary)
		require.NotNil(t, cfg.Conversation.Summary.Temperature)
		require.Equal(t, 0.0, *cfg.Conversation.Summary.Temperature)
	})

	t.Run("positive temperature is decoded", func(t *testing.T) {
		cfg := decode(t, `conversation:
  summary:
    temperature: 0.7
`)
		require.NotNil(t, cfg.Conversation)
		require.NotNil(t, cfg.Conversation.Summary)
		require.NotNil(t, cfg.Conversation.Summary.Temperature)
		require.Equal(t, 0.7, *cfg.Conversation.Summary.Temperature)
	})

	t.Run("missing summary section stays nil", func(t *testing.T) {
		cfg := decode(t, `conversation:
  max_rounds: 3
`)
		require.NotNil(t, cfg.Conversation)
		require.Nil(t, cfg.Conversation.Summary)
	})
}
