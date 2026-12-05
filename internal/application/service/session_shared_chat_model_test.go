package service

import (
	"context"
	"strings"
	"testing"
	"time"

	chatpipeline "github.com/Tencent/WeKnora/internal/application/service/chat_pipeline"
	"github.com/Tencent/WeKnora/internal/event"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestSharedKBChatModelSelection(t *testing.T) {
	for _, tc := range []struct {
		name, override, wantID                 string
		documents, denied, builtin, restricted bool
		wantTenant                             uint64
	}{
		{name: "owner private model", wantID: "owner-model", wantTenant: 1},
		{name: "document only", documents: true, wantID: "owner-model", wantTenant: 1},
		{name: "caller override", override: "caller-model", wantID: "caller-model", wantTenant: 2},
		{
			name: "foreign override cannot choose unrelated model", override: "owner-other",
			wantID: "owner-model", wantTenant: 1,
		},
		{name: "builtin bound to KB", builtin: true, wantID: "owner-model", wantTenant: 1},
		{name: "unshared KB rejected", denied: true},
		{name: "key scope still fences a trusted KB grant", restricted: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, svc, models := sharedChatFixture()
			if tc.denied {
				ctx = context.WithValue(context.Background(), types.TenantIDContextKey, uint64(2))
			}
			if tc.restricted {
				ctx = types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{
					KeyID: 1, KnowledgeBaseRestricted: true, KnowledgeBaseIDs: types.StringArray{"other"},
				})
			}
			if tc.builtin {
				models.modelsByID["owner-model"].IsBuiltin = true
				models.modelsByID["owner-model"].TenantID = 99
			}
			kbIDs, knowledgeIDs := []string{"shared"}, []string(nil)
			if tc.documents {
				kbIDs, knowledgeIDs = nil, []string{"doc"}
			}
			req := &types.QARequest{SummaryModelID: tc.override}
			id, tenant, err := svc.resolveChatModelForOwner(ctx, req, kbIDs, knowledgeIDs)
			if tc.denied || tc.restricted {
				require.Error(t, err)
				require.Empty(t, models.lookups, "no model lookup before KB authorization")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantID, id)
			require.Equal(t, tc.wantTenant, tenant)
			require.Equal(t, uint64(2), types.MustTenantIDFromContext(ctx))
			require.Equal(t, uint64(2), types.CallerFromContext(ctx).TenantID)
		})
	}
}

func TestSharedKBModelFallbackUsesOwner(t *testing.T) {
	ctx, svc, models := sharedChatFixture()
	bus := event.NewEventBus()
	done := make(chan string, 1)
	var delivered strings.Builder
	bus.On(event.EventAgentFinalAnswer, func(_ context.Context, evt event.Event) error {
		data := evt.Data.(event.AgentFinalAnswerData)
		delivered.WriteString(data.Content)
		if data.Done {
			done <- delivered.String()
		}
		return nil
	})
	cm := &types.ChatManage{PipelineRequest: types.PipelineRequest{
		ChatModelID: "owner-model", ChatModelTenantID: 1, FallbackPrompt: "Answer {{.Query}}", Query: "question",
	}, PipelineContext: types.PipelineContext{EventBus: bus.AsEventBusInterface()}}
	svc.handleModelFallback(ctx, cm)
	select {
	case answer := <-done:
		require.Equal(t, "ok", answer)
	case <-time.After(3 * time.Second):
		t.Fatal("fallback did not finish")
	}
	require.Equal(t, []uint64{1}, models.tenants)
}

func TestSharedKBMissingModelReturnsPipelineError(t *testing.T) {
	ctx, svc, models := sharedChatFixture()
	delete(models.modelsByID, "owner-model")
	svc.eventManager = chatpipeline.NewEventManager()
	chatpipeline.NewPluginChatCompletionStream(svc.eventManager, models)
	err := svc.KnowledgeQA(ctx, &types.QARequest{
		Session: &types.Session{ID: "session-b", TenantID: 2}, TurnLeaseHeld: true,
		KnowledgeBaseIDs: []string{"shared"}, Query: "question",
	}, event.NewEventBus())
	require.ErrorIs(t, err, ErrModelNotFound)
	require.Equal(t, []uint64{1}, models.tenants)
}

func TestSharedKBRemoteModelPriority(t *testing.T) {
	ctx, svc, models := sharedChatFixture()
	kbs := svc.knowledgeBaseService.(*sharedChatKBs)
	kbs.kbs["local"] = &types.KnowledgeBase{ID: "local", TenantID: 2, SummaryModelID: "caller-model"}
	models.modelsByID["caller-model"].Source = types.ModelSourceLocal
	id, tenant, err := svc.resolveChatModelForOwner(ctx, &types.QARequest{}, []string{"local", "shared"}, nil)
	require.NoError(t, err)
	require.Equal(t, "owner-model", id)
	require.Equal(t, uint64(1), tenant)
}
