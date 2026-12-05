package repository

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestAgentUseAccessPersistsBuiltinPolicyWithoutChangingConfig(t *testing.T) {
	require.NoError(t, types.LoadBuiltinAgentsConfig(filepath.Join("..", "..", "..", "config")))
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.CustomAgent{}))
	repo := NewCustomAgentRepository(db)
	ctx := context.Background()
	policy := &types.AgentUseAccess{Mode: "restricted"}
	require.NoError(t, repo.SetAgentUseAccess(ctx, 7, types.BuiltinSmartReasoningID, policy))
	agent, err := repo.GetAgentByID(ctx, types.BuiltinSmartReasoningID, 7)
	require.NoError(t, err)
	require.Equal(t, policy, agent.UseAccess)
	defaultAgent := types.GetBuiltinAgent(types.BuiltinSmartReasoningID, 7)
	require.Equal(t, defaultAgent.Config.AgentMode, agent.Config.AgentMode)
	stale := *agent
	stale.UseAccess = nil
	stale.Config.SystemPrompt = "custom prompt"
	require.NoError(t, repo.UpdateAgent(ctx, &stale))
	agent, err = repo.GetAgentByID(ctx, types.BuiltinSmartReasoningID, 7)
	require.NoError(t, err)
	require.Equal(t, policy, agent.UseAccess)
	require.Equal(t, "custom prompt", agent.Config.SystemPrompt)
	_, err = repo.GetAgentByID(ctx, types.BuiltinSmartReasoningID, 8)
	require.ErrorIs(t, err, ErrCustomAgentNotFound)
	require.ErrorIs(t, repo.SetAgentUseAccess(ctx, 8, "missing-custom", policy), ErrCustomAgentNotFound)
}
