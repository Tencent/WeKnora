package chatpipeline

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recentMessagesStub struct {
	interfaces.MessageService
	messages []*types.Message
}

func (s *recentMessagesStub) GetRecentMessagesBySession(context.Context, string, int) ([]*types.Message, error) {
	return s.messages, nil
}

func TestLoadAndProcessHistoryKeepsImageOnlyTurn(t *testing.T) {
	at := time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)
	svc := &recentMessagesStub{messages: []*types.Message{
		{RequestID: "r1", Role: "user", Images: types.MessageImages{{URL: "resource://img"}}, CreatedAt: at},
		{RequestID: "r1", Role: "assistant", Content: "a cat", CreatedAt: at.Add(time.Second)},
	}}
	ctx := context.WithValue(context.Background(), types.LanguageContextKey, "zh-CN")

	history, err := loadAndProcessHistory(ctx, svc, "s1", 5, 20)
	require.NoError(t, err)

	require.Len(t, history, 1, "an image-only turn must stay in history for follow-up questions")
	assert.Equal(t, types.UploadOnlyQuestion("zh-CN"), history[0].Query)
	assert.Equal(t, "a cat", history[0].Answer)
}

func TestLoadHistoryPluginKeepsOnlyAuthorizedProvenance(t *testing.T) {
	proof := func(id string) types.MessageExecutionContext {
		return types.MessageExecutionContext{DocumentProvenance: &types.MessageDocumentProvenance{
			Version: types.MessageDocumentSourceVersion,
			Sources: []types.ToolDocumentSource{{KnowledgeBaseID: "fixture-kb", KnowledgeID: id}},
		}}
	}
	when := time.Now()
	svc := &recentMessagesStub{messages: []*types.Message{
		{RequestID: "old", Role: "user", Content: "old question", CreatedAt: when},
		{RequestID: "old", Role: "assistant", Content: "unverified"},
		{RequestID: "revoked", Role: "user", Content: "revoked question", CreatedAt: when},
		{RequestID: "revoked", Role: "assistant", Content: "revoked", ExecutionContext: proof("revoked")},
		{RequestID: "granted", Role: "user", Content: "granted question", CreatedAt: when},
		{RequestID: "granted", Role: "assistant", Content: "granted", ExecutionContext: proof("granted")},
	}}
	manager := NewEventManager()
	granted := true
	manager.documentACL = historyChecker(func(_ context.Context, kb, id string) (bool, error) {
		return granted && kb == "fixture-kb" && id == "granted", nil
	})
	NewPluginLoadHistory(manager, svc, nil)
	turn := &types.ChatManage{PipelineRequest: types.PipelineRequest{SessionID: "fixture", MaxRounds: 5}}
	require.Nil(t, manager.Trigger(t.Context(), types.LOAD_HISTORY, turn))
	require.Len(t, turn.History, 1)
	assert.Equal(t, "granted", turn.History[0].Answer)

	granted = false
	pluginErr := manager.Trigger(t.Context(), types.CHAT_COMPLETION_STREAM, turn)
	require.NotNil(t, pluginErr)
	require.ErrorIs(t, pluginErr.Err, errModelDocumentAccess)
}

type historyChecker func(context.Context, string, string) (bool, error)

func (f historyChecker) Check(ctx context.Context, kb, id string) (bool, error) {
	return f(ctx, kb, id)
}
