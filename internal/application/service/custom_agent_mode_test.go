package service

import (
	"context"
	"slices"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type captureAgentRepo struct {
	interfaces.CustomAgentRepository
	saved *types.CustomAgent
}

func (r *captureAgentRepo) CreateAgent(_ context.Context, agent *types.CustomAgent) error {
	r.saved = agent
	return nil
}

func (r *captureAgentRepo) GetAgentByID(context.Context, string, uint64) (*types.CustomAgent, error) {
	return r.saved, nil
}

func TestCopyAgentDropsRetiredDatabaseQuery(t *testing.T) {
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	for _, tt := range []struct {
		name   string
		source []string
		want   []string
	}{
		{"unset", nil, nil},
		{"database only", []string{"database_query"}, []string{}},
		{"mixed", []string{"database_query", "read_document"}, []string{"read_document"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			source := &types.CustomAgent{
				ID: "source", Name: "Original", TenantID: 1,
				Config: types.CustomAgentConfig{AllowedTools: slices.Clone(tt.source)},
			}
			repo := &captureAgentRepo{saved: source}
			svc := &customAgentService{repo: repo}
			copied, err := svc.CopyAgent(ctx, source.ID)
			require.NoError(t, err)
			require.Equal(t, tt.want, copied.Config.AllowedTools)
			require.Equal(t, tt.want, repo.saved.Config.AllowedTools)
			require.Equal(t, tt.source, source.Config.AllowedTools)
		})
	}
}

func TestCreateAgentDefaultsOmittedModeToSmartReasoning(t *testing.T) {
	repo := &captureAgentRepo{}
	svc := &customAgentService{repo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	created, err := svc.CreateAgent(ctx, &types.CustomAgent{Name: "天气查询助手"})
	if err != nil {
		t.Fatal(err)
	}
	if created.Config.AgentMode != types.AgentModeSmartReasoning {
		t.Fatalf("agent_mode = %q, want smart-reasoning", created.Config.AgentMode)
	}
	if !created.Config.MultiTurnEnabled {
		t.Fatal("smart-reasoning agent should keep earlier turns")
	}
	if created.Config.MaxIterations != types.UnlimitedMaxIterations {
		t.Fatalf("new agent max_iterations = %d, want unlimited", created.Config.MaxIterations)
	}
	if got := types.AgentRoundMaxCompletionTokens(created.Config.MaxCompletionTokens); got != 24576 {
		t.Fatalf("new agent completion budget = %d, want 24576", got)
	}
}

func TestCreateAgentKeepsExplicitQuickAnswer(t *testing.T) {
	repo := &captureAgentRepo{}
	svc := &customAgentService{repo: repo}
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(1))

	created, err := svc.CreateAgent(ctx, &types.CustomAgent{
		Name:   "知识库问答",
		Config: types.CustomAgentConfig{AgentMode: types.AgentModeQuickAnswer},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created.Config.AgentMode != types.AgentModeQuickAnswer {
		t.Fatalf("agent_mode = %q, want quick-answer", created.Config.AgentMode)
	}
}
