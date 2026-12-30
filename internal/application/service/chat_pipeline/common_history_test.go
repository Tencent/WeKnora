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

	history, err := loadAndProcessHistory(ctx, svc, nil, "s1", 5, 20)
	require.NoError(t, err)

	require.Len(t, history, 1, "an image-only turn must stay in history for follow-up questions")
	assert.Equal(t, types.UploadOnlyQuestion("zh-CN"), history[0].Query)
	assert.Equal(t, "a cat", history[0].Answer)
}

type historyKnowledgeRepo struct {
	interfaces.KnowledgeRepository
	documents []*types.Knowledge
}

func (r *historyKnowledgeRepo) GetKnowledgeBatchByIDOnly(context.Context, []string) ([]*types.Knowledge, error) {
	return r.documents, nil
}

func TestLoadAndProcessHistorySkipsAnswersBasedOnInactiveDocuments(t *testing.T) {
	end := time.Now().Add(-time.Hour)
	messages := &recentMessagesStub{messages: []*types.Message{
		{RequestID: "old", Role: "user", Content: "What is the code?"},
		{
			RequestID: "old", Role: "assistant", Content: "Old code",
			KnowledgeReferences: types.References{{KnowledgeID: "expired"}},
		},
		{RequestID: "current", Role: "user", Content: "Where is the filed copy?"},
		{
			RequestID: "current", Role: "assistant", Content: "In the archive",
			KnowledgeReferences: types.References{{KnowledgeID: "active"}},
		},
	}}
	repo := &historyKnowledgeRepo{documents: []*types.Knowledge{
		{ID: "expired", KnowledgeValidity: types.KnowledgeValidity{ValidUntil: &end}},
		{ID: "active"},
	}}

	history, err := loadAndProcessHistory(context.Background(), messages, repo, "s1", 5, 20)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, "In the archive", history[0].Answer)
}
