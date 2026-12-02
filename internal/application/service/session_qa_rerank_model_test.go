package service

import (
	"context"
	"errors"
	"testing"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type qaRerankModels struct {
	interfaces.ModelService
	models       []*types.Model
	err          error
	listCalls    int
	listedTenant uint64
}

func (m *qaRerankModels) ListModels(ctx context.Context) ([]*types.Model, error) {
	m.listCalls++
	m.listedTenant = types.MustTenantIDFromContext(ctx)
	return m.models, m.err
}

func (m *qaRerankModels) GetModelByID(context.Context, string) (*types.Model, error) {
	return &types.Model{ID: "chat", Type: types.ModelTypeKnowledgeQA}, nil
}

func TestResolveKnowledgeQARerankModel(t *testing.T) {
	for _, tc := range []struct {
		name, explicit, tenant, system, want string
		listErr                              error
		models                               []*types.Model
		wantLists                            int
	}{
		{name: "agent_override", explicit: "agent", tenant: "tenant", system: "system", want: "agent"},
		{name: "tenant_default", tenant: "tenant", system: "system", want: "tenant"},
		{name: "enterprise_default", system: "system", want: "system"},
		{name: "active_legacy_only", models: []*types.Model{
			nil,
			{ID: "chat", Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
			{ID: "inactive", Type: types.ModelTypeRerank},
			{ID: "active", Type: types.ModelTypeRerank, Status: types.ModelStatusActive},
		}, want: "active", wantLists: 1},
		{name: "no_available_model", wantLists: 1},
		{name: "catalog_failure", listErr: errors.New("catalog unavailable"), wantLists: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models := &qaRerankModels{models: tc.models, err: tc.listErr}
			svc := &sessionService{modelService: models, modelPolicy: &stubModelPolicy{rerankID: tc.system}}
			ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(17))
			ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
				ID: 17, RetrievalConfig: &types.RetrievalConfig{RerankModelID: tc.tenant},
			})
			require.Equal(t, tc.want, svc.resolveKnowledgeQARerankModel(ctx, tc.explicit))
			require.Equal(t, tc.wantLists, models.listCalls)
			if tc.wantLists > 0 {
				require.EqualValues(t, 17, models.listedTenant, "legacy models use the caller tenant")
			}
		})
	}
}

type qaRerankCapture struct {
	model string
	seen  bool
}

func (*qaRerankCapture) ActivationEvents() []types.EventType {
	return []types.EventType{types.CHUNK_RERANK, types.CHAT_COMPLETION_STREAM}
}

func (c *qaRerankCapture) OnEvent(_ context.Context, kind types.EventType,
	request *types.ChatManage, next func() *chatpipeline.PluginError,
) *chatpipeline.PluginError {
	if kind == types.CHUNK_RERANK {
		c.model, c.seen = request.RerankModelID, true
	}
	return next()
}

// Exercise the real KnowledgeQA setup and event dispatch. A helper-only test
// would also pass before the missing call in the pipeline was fixed.
func TestKnowledgeQADispatchResolvesRerankOnlyForRetrieval(t *testing.T) {
	for _, retrieval := range []bool{false, true} {
		t.Run(map[bool]string{false: "pure_chat", true: "retrieval"}[retrieval], func(t *testing.T) {
			models := &qaRerankModels{models: []*types.Model{
				{ID: "legacy", Type: types.ModelTypeRerank, Status: types.ModelStatusActive},
			}}
			manager := chatpipeline.NewEventManager()
			capture := &qaRerankCapture{}
			manager.Register(capture)
			svc := &sessionService{
				cfg: &config.Config{Conversation: &config.ConversationConfig{
					Summary: &config.SummaryConfig{},
				}},
				modelService: models, eventManager: manager,
			}
			ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(17))
			err := svc.KnowledgeQA(ctx, &types.QARequest{
				Session: &types.Session{ID: "qa-rerank", TenantID: 17}, SummaryModelID: "chat",
				Query: "fixture", WebSearchEnabled: retrieval, TurnLeaseHeld: true,
			}, event.NewEventBus())
			require.NoError(t, err)
			require.Equal(t, retrieval, capture.seen)
			if retrieval {
				require.Equal(t, "legacy", capture.model)
				require.Equal(t, 1, models.listCalls)
			} else {
				require.Zero(t, models.listCalls, "pure chat must not perform unused catalog lookups")
			}
		})
	}
}
