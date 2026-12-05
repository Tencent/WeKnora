package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUnlimitedOCRConfigRoundTrip(t *testing.T) {
	var config ParserEngineConfig
	raw := []byte(`{"unlimited_ocr_endpoint":"http://sglang:10000","unlimited_ocr_model":"custom"}`)
	require.NoError(t, json.Unmarshal(raw, &config))
	require.Equal(t, "http://sglang:10000", config.ToOverridesMap()["unlimited_ocr_endpoint"])
	require.Equal(t, "custom", config.ToOverridesMap()["unlimited_ocr_model"])
	encoded, err := config.Value()
	require.NoError(t, err)
	var restored ParserEngineConfig
	require.NoError(t, restored.Scan(encoded.([]byte)))
	require.Equal(t, config, restored)
}
