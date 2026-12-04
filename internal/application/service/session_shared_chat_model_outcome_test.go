package service

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type sharedChatKBs struct{ tagTargetKnowledgeBaseService }

func (s *sharedChatKBs) GetKnowledgeBaseByID(_ context.Context, id string) (*types.KnowledgeBase, error) {
	return s.kbs[id], nil
}

type sharedChatModels struct {
	stubModelService
	lookups []string
	tenants []uint64
}

func (s *sharedChatModels) GetModelByID(ctx context.Context, id string) (*types.Model, error) {
	s.lookups = append(s.lookups, id)
	tenant := types.MustTenantIDFromContext(ctx)
	model := s.modelsByID[id]
	if model == nil || (model.TenantID != tenant && !model.IsBuiltin) {
		return nil, ErrModelNotFound
	}
	return model, nil
}

func (s *sharedChatModels) GetChatModel(ctx context.Context, id string) (chat.Chat, error) {
	s.tenants = append(s.tenants, types.MustTenantIDFromContext(ctx))
	if _, err := s.GetModelByID(ctx, id); err != nil {
		return nil, err
	}
	return s.chatModel, nil
}

func sharedChatFixture() (context.Context, *sessionService, *sharedChatModels) {
	ctx := context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))
	kb := &types.KnowledgeBase{ID: "shared", TenantID: 1, SummaryModelID: "owner-model"}
	ctx = (&access.KBAccess{
		KnowledgeBase: kb, Caller: types.CallerFromContext(ctx), EffectiveTenantID: 1, Permission: types.OrgRoleViewer,
	}).WithGrant(ctx)
	models := &sharedChatModels{stubModelService: stubModelService{
		chatModel: &captureChatModel{},
		modelsByID: map[string]*types.Model{
			"owner-model": {
				ID: "owner-model", TenantID: 1, Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
			},
			"caller-model": {
				ID: "caller-model", TenantID: 2, Type: types.ModelTypeKnowledgeQA, Source: types.ModelSourceRemote,
			},
			"owner-other": {ID: "owner-other", TenantID: 1, Type: types.ModelTypeKnowledgeQA},
		},
	}}
	svc := &sessionService{
		cfg:          &config.Config{Conversation: &config.ConversationConfig{Summary: &config.SummaryConfig{}}},
		modelService: models,
		knowledgeBaseService: &sharedChatKBs{tagTargetKnowledgeBaseService{
			kbs: map[string]*types.KnowledgeBase{"shared": kb},
		}},
		knowledgeService: &tagTargetKnowledgeService{knowledges: []*types.Knowledge{
			{ID: "doc", KnowledgeBaseID: "shared", TenantID: 1},
		}},
	}
	return ctx, svc, models
}

// Exercise the public service entry and real streaming completion plugin, not
// just the selector: dropping model ownership from ChatManage breaks this test.
func TestKnowledgeQASharedKBStreamsWithOwnerModel(t *testing.T) {
	for _, override := range []string{"", "caller-model"} {
		t.Run("override="+override, func(t *testing.T) {
			ctx, svc, models := sharedChatFixture()
			svc.eventManager = chatpipeline.NewEventManager()
			chatpipeline.NewPluginChatCompletionStream(svc.eventManager, models)
			bus := event.NewEventBus()
			done := make(chan event.AgentFinalAnswerData, 1)
			bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
				data := evt.Data.(event.AgentFinalAnswerData)
				if data.Done {
					done <- data
				}
				return nil
			})
			err := svc.KnowledgeQA(ctx, &types.QARequest{
				Session: &types.Session{ID: "session-b", TenantID: 2}, TurnLeaseHeld: true,
				KnowledgeBaseIDs: []string{"shared"}, SummaryModelID: override, Query: "question",
			}, bus)
			require.NoError(t, err)
			select {
			case answer := <-done:
				require.Equal(t, "ok", answer.Content)
			case <-time.After(3 * time.Second):
				t.Fatal("answer stream did not finish")
			}
			expected := uint64(1)
			if override != "" {
				expected = 2
			}
			require.Equal(t, []uint64{expected}, models.tenants)
			require.Equal(t, uint64(2), types.MustTenantIDFromContext(ctx))
		})
	}
}
