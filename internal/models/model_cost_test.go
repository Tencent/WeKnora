package models_test

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/models"
	"github.com/Tencent/WeKnora/internal/models/catalog"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestModelCostPreservesPromptLengthTier(t *testing.T) {
	raw := []byte(`{"input":0.1,"output":0.5,"cache_read":0.01,"cache_write":0.125,
		"over":{"prompt_tokens":100000,"input":0.5,"output":2.5,"cache_read":0.05,"cache_write":0.625}}`)
	var cost models.ModelCost
	require.NoError(t, json.Unmarshal(raw, &cost))
	encoded, err := json.Marshal(cost)
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(encoded))
}

func TestHaikuPricingThreshold(t *testing.T) {
	c := catalog.New(catalog.BuiltinModels("anthropic"))
	model, ok := c.FindModel("claude-haiku-5-5", types.ModelTypeKnowledgeQA)
	require.True(t, ok)
	require.NotNil(t, model.Cost)
	base := models.ModelCost{Input: 0.1, Output: 0.5, CacheRead: 0.01, CacheWrite: 0.125}
	long := models.ModelCost{Input: 0.5, Output: 2.5, CacheRead: 0.05, CacheWrite: 0.625}
	for _, tc := range []struct {
		tokens int
		want   models.ModelCost
	}{
		{0, base},
		{99999, base},
		{100000, base},
		{100001, long},
		{300000, long},
		// 20K uncached + 70K cache reads + 20,001 cache writes.
		{20000 + 70000 + 20001, long},
	} {
		require.Equal(t, tc.want, model.Cost.ForPromptTokens(tc.tokens), "prompt tokens: %d", tc.tokens)
	}
	require.Equal(t, 0.1, model.Cost.Input, "selecting a tier must not mutate catalog rates")
	require.NotNil(t, model.Cost.Over)
}

func TestFlatPricingAndTierCurrency(t *testing.T) {
	flat := models.ModelCost{Input: 1, Output: 2, CacheRead: 0.5, CacheWrite: 1.25, Currency: "CNY"}
	require.Equal(t, flat, flat.ForPromptTokens(1000000))
	encoded, err := json.Marshal(flat)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), `"over"`, "flat-price JSON remains unchanged")
	tiered := flat
	tiered.Over = &models.ModelCostTier{PromptTokens: 100, Input: 3, Output: 4}
	require.Equal(t, models.ModelCost{Input: 3, Output: 4, Currency: "CNY"}, tiered.ForPromptTokens(101))
	// Zero cache prices in the tier are prices, not instructions to inherit.
	require.Equal(t, 0.5, tiered.CacheRead)
}
