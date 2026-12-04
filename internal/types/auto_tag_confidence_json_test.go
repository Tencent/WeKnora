package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutoTagConfidenceJSONPreservesExplicitZeroAndFalse(t *testing.T) {
	var config AutoTagConfig
	require.NoError(t, json.Unmarshal([]byte(
		`{"enabled":true,"min_confidence":0,"require_confidence":false}`,
	), &config))
	raw, err := config.Value()
	require.NoError(t, err)
	require.JSONEq(t, `{"enabled":true,"min_confidence":0,"require_confidence":false}`, string(raw.([]byte)))
}

func TestAutoTagConfidenceLegacyJSONDoesNotAddPolicyFields(t *testing.T) {
	var config AutoTagConfig
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"max_tags":2}`), &config))
	raw, err := config.Value()
	require.NoError(t, err)
	require.JSONEq(t, `{"enabled":true,"max_tags":2}`, string(raw.([]byte)))
}
