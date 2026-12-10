package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/types"
)

// The PUT settings delta carries summary_config like every other KB setting;
// nil means "no change", so a client that predates the field cannot wipe it.
func TestUpdateKnowledgeBaseAppliesSummaryConfig(t *testing.T) {
	repo := newFakeKBRepo()
	repo.rows["kb-1"] = &types.KnowledgeBase{ID: "kb-1", Name: "old", TenantID: 1}
	svc := &knowledgeBaseService{repo: repo}
	ctx := context.Background()

	kb, err := svc.UpdateKnowledgeBase(ctx, "kb-1", "kb", "d", &types.KnowledgeBaseConfig{
		SummaryConfig: &types.KnowledgeBaseSummaryConfig{CustomInstructions: "focus on contracts"},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, kb.SummaryConfig)
	assert.Equal(t, "focus on contracts", kb.SummaryConfig.CustomInstructions)

	kb, err = svc.UpdateKnowledgeBase(ctx, "kb-1", "kb", "d", &types.KnowledgeBaseConfig{}, nil)
	require.NoError(t, err)
	require.NotNil(t, kb.SummaryConfig, "an update that omits summary_config keeps it")
	assert.Equal(t, "focus on contracts", kb.SummaryConfig.CustomInstructions)
}
