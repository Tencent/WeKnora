package types

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestQuestionGenerationModelLegacyJSONIsStable(t *testing.T) {
	legacy := QuestionGenerationConfig{Enabled: false, QuestionCount: 0}
	value, err := legacy.Value()
	require.NoError(t, err)
	require.Equal(t, []byte(`{"enabled":false,"question_count":0}`), value,
		"inherited model selection must not rewrite legacy persisted configuration")
	legacy.ModelID = "questions"
	value, err = legacy.Value()
	require.NoError(t, err)
	var restored QuestionGenerationConfig
	require.NoError(t, restored.Scan(value))
	require.Equal(t, legacy, restored)
	var config map[string]any
	require.NoError(t, json.Unmarshal(value.([]byte), &config))
	require.Equal(t, "questions", config["model_id"])
	require.Equal(t, false, config["enabled"])
	require.Equal(t, float64(0), config["question_count"])
}
