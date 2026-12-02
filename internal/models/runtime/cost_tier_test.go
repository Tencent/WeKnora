package runtime_test

import (
	"encoding/json"
	"testing"

	modelruntime "github.com/Tencent/WeKnora/internal/models/runtime"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestRuntimePreservesAndOwnsPricingTiers(t *testing.T) {
	rt := modelruntime.New()
	require.NoError(t, rt.Reload([]byte(`{"providers":{"anthropic":{"models":[{
		"id":"claude-haiku-5-5","cost":{"input":1,"output":2,"currency":"CNY",
		"over":{"prompt_tokens":100,"input":3,"output":4}}}]}}}`), ""))
	provider, ok := rt.Get("anthropic")
	require.True(t, ok)
	model, ok := provider.FindModel("claude-haiku-5-5", types.ModelTypeKnowledgeQA)
	require.True(t, ok)
	require.NotNil(t, model.Cost.Over)
	require.Equal(t, 3.0, model.Cost.ForPromptTokens(101).Input)
	encoded, err := json.Marshal(model)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, json.Unmarshal(encoded, &payload))
	require.Equal(t, 100.0, payload["cost"].(map[string]any)["over"].(map[string]any)["prompt_tokens"])
	model.Cost.Over.Input = 999
	again, ok := provider.FindModel("claude-haiku-5-5", types.ModelTypeKnowledgeQA)
	require.True(t, ok)
	require.Equal(t, 3.0, again.Cost.Over.Input, "returned tiers must not share mutable catalog state")
}
