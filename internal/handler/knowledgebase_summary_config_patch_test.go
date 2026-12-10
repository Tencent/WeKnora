package handler

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// A PATCH that carries summary_config reaches the service as a config delta; a
// PATCH that omits the key is not a change, so the stored instructions survive.
func TestApplyKnowledgeBasePatchSummaryConfig(t *testing.T) {
	kb := &types.KnowledgeBase{
		Name:          "kb",
		SummaryConfig: &types.KnowledgeBaseSummaryConfig{CustomInstructions: "keep me"},
	}

	patched, err := applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{}, map[string]json.RawMessage{
		"summary_config": json.RawMessage(`{"custom_instructions":"focus on contracts"}`),
	})
	require.NoError(t, err)
	require.NotNil(t, patched.Config)
	require.NotNil(t, patched.Config.SummaryConfig)
	assert.Equal(t, "focus on contracts", patched.Config.SummaryConfig.CustomInstructions)

	omitted, err := applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{}, nil)
	require.NoError(t, err)
	assert.Nil(t, omitted.Config, "an omitted summary_config is not a change")

	// A partial object inherits what the knowledge base already holds.
	merged, err := applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{}, map[string]json.RawMessage{
		"summary_config": json.RawMessage(`{}`),
	})
	require.NoError(t, err)
	require.NotNil(t, merged.Config)
	require.NotNil(t, merged.Config.SummaryConfig)
	assert.Equal(t, "keep me", merged.Config.SummaryConfig.CustomInstructions)

	invalid, err := applyKnowledgeBasePatch(kb, PatchKnowledgeBaseRequest{}, map[string]json.RawMessage{
		"summary_config": json.RawMessage(`{"custom_instructions":42}`),
	})
	require.Error(t, err, "a wrong field type must be rejected, not silently dropped")
	assert.Nil(t, invalid.Config)
}
