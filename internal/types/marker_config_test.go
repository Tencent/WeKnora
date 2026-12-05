package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMarkerParserConfigRoundTrip(t *testing.T) {
	var config ParserEngineConfig
	require.NoError(t, json.Unmarshal([]byte(`{"marker_endpoint":"http://marker:8000"}`), &config))
	require.Equal(t, "http://marker:8000", config.ToOverridesMap()["marker_endpoint"])
	encoded, err := config.Value()
	require.NoError(t, err)
	var restored ParserEngineConfig
	require.NoError(t, restored.Scan(encoded.([]byte)))
	require.Equal(t, config, restored)
}
