package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/agent/tools"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/models/rerank"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type priorSessionKB struct {
	interfaces.KnowledgeBaseService
}

func (priorSessionKB) HybridSearch(context.Context, string, types.SearchParams) ([]*types.SearchResult, error) {
	return []*types.SearchResult{
		{KnowledgeID: "channel", Score: 1},
		{KnowledgeID: "current", Score: 0.99},
		{KnowledgeID: "previous", Score: 0.9},
	}, nil
}

func TestSearchConversationsSkipsCurrentSessionBeforeLimit(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&types.Session{}, &types.Message{}, &types.MessageArtifactRecord{}, &testListSessionsIMChannelSession{},
	))

	const owner = "web_user:alice"
	prior := &types.Session{TenantID: 7, UserID: owner, Title: "Previous project"}
	active := &types.Session{TenantID: 7, UserID: owner, Title: "Current project"}
	require.NoError(t, db.Create(prior).Error)
	require.NoError(t, db.Create(active).Error)
	now := time.Now().UTC()
	// A higher-scored channel message must not displace a personal match.
	channel := &types.Session{TenantID: 7, Title: "Channel"}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&testListSessionsIMChannelSession{SessionID: channel.ID, Platform: "wecom"}).Error)
	require.NoError(t, db.Create(&types.Message{
		SessionID: channel.ID, Role: "user", Content: "release in channel",
		CreatedAt: now.Add(time.Minute), KnowledgeID: "channel",
	}).Error)
	require.NoError(t, db.Create(&types.Message{
		SessionID: prior.ID, Role: "user", RequestID: "earlier", Content: "release schedule",
		CreatedAt: now.Add(-time.Hour), KnowledgeID: "previous",
	}).Error)
	require.NoError(t, db.Create(&types.Message{
		SessionID: prior.ID, Role: "assistant", RequestID: "earlier", Content: "Friday at noon",
		CreatedAt: now.Add(-time.Hour + time.Second),
	}).Error)
	require.NoError(t, db.Create(&types.Message{
		SessionID: active.ID, Role: "user", Content: "release notes", KnowledgeID: "current", CreatedAt: now,
	}).Error)
	for i := 1; i < 12; i++ {
		require.NoError(t, db.Create(&types.Message{
			SessionID: active.ID, Role: "user", Content: "release status",
			CreatedAt: now.Add(time.Duration(i) * time.Second),
		}).Error)
	}

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	service := &messageService{messageRepo: repository.NewMessageRepository(db)}
	result, err := tools.NewSearchConversationsTool(service, owner, active.ID).Execute(
		ctx, json.RawMessage(`{"query":"release","limit":1}`),
	)
	require.NoError(t, err)
	require.Contains(t, result.Output, "Friday at noon")
	require.NotContains(t, result.Output, "Current project")
	require.Equal(t, 1, result.Data["matches"])

	// The ordinary search API must still find the active chat.
	all, err := service.SearchMessages(ctx, &types.MessageSearchParams{
		Query: "release", OwnerID: owner, Limit: 1,
	})
	require.NoError(t, err)
	require.Len(t, all.Items, 1)
	require.Equal(t, active.ID, all.Items[0].SessionID)

	currentOnly, err := service.SearchMessages(ctx, &types.MessageSearchParams{
		Query: "release", OwnerID: owner, SessionIDs: []string{active.ID}, ExcludeSessionID: active.ID,
	})
	require.NoError(t, err)
	require.Empty(t, currentOnly.Items)

	// A vector hit from this conversation must not take the grouped result slot either.
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, &types.Tenant{
		ID: 7, ChatHistoryConfig: &types.ChatHistoryConfig{
			Enabled: true, EmbeddingModelID: "model", KnowledgeBaseID: "history",
		},
	})
	service.kbService = priorSessionKB{}
	service.modelService = priorSessionModel{}
	tenant, _ := types.TenantInfoFromContext(ctx)
	tenant.RetrievalConfig = &types.RetrievalConfig{RerankModelID: "rank", RerankTopK: 1}
	vector, err := service.SearchMessages(ctx, &types.MessageSearchParams{
		Query: "launch", Mode: types.MessageSearchModeVector, OwnerID: owner, Limit: 1, ExcludeSessionID: active.ID,
	})
	require.NoError(t, err)
	require.Len(t, vector.Items, 1)
	require.Equal(t, prior.ID, vector.Items[0].SessionID)
	require.Equal(t, "Friday at noon", vector.Items[0].AnswerContent)
	require.Equal(t, "vector", vector.Items[0].MatchType)

	// The fourth keyword hit must still receive both keyword and vector credit.
	for i := 1; i <= 3; i++ {
		require.NoError(t, db.Create(&types.Message{
			SessionID: prior.ID, Role: "user", Content: "release checklist",
			CreatedAt: now.Add(-time.Duration(i) * time.Minute),
		}).Error)
	}
	hybrid, err := tools.NewSearchConversationsTool(service, owner, active.ID).Execute(
		ctx, json.RawMessage(`{"query":"release","limit":1}`),
	)
	require.NoError(t, err)
	require.Contains(t, hybrid.Output, "Friday at noon")
	require.Equal(t, 1, hybrid.Data["matches"])
}

type priorSessionModel struct{ interfaces.ModelService }

func (priorSessionModel) GetRerankModel(context.Context, string) (rerank.Reranker, error) {
	return priorSessionRanker{}, nil
}

type priorSessionRanker struct{ rerank.Reranker }

func (priorSessionRanker) Rerank(_ context.Context, _ string, _ []string) ([]rerank.RankResult, error) {
	// Keep the first hit. An active-session hit must not occupy this slot.
	return []rerank.RankResult{{Index: 0, RelevanceScore: 1}}, nil
}

func TestSearchMessagesKeepsKeywordMatchWhenPairing(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(&types.Session{}, &types.Message{}, &types.MessageArtifactRecord{}))
	const owner = "web_user:alice"
	session := &types.Session{TenantID: 7, UserID: owner, Title: "Release"}
	require.NoError(t, db.Create(session).Error)
	start := time.Date(2026, 10, 1, 23, 59, 59, 0, time.UTC)
	require.NoError(t, db.Create(&types.Message{
		SessionID: session.ID, Role: "user", RequestID: "release",
		Content: "Which ticket?", CreatedAt: start,
	}).Error)
	require.NoError(t, db.Create(&types.Message{
		SessionID: session.ID, Role: "assistant", RequestID: "release",
		Content: "Ticket ABC123", CreatedAt: start.Add(2 * time.Second),
	}).Error)

	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(7))
	svc := &messageService{messageRepo: repository.NewMessageRepository(db)}
	for _, query := range []string{"ABC123", "Which", "ticket"} {
		t.Run(query, func(t *testing.T) {
			got, err := svc.SearchMessages(ctx, &types.MessageSearchParams{
				Query: query, Mode: types.MessageSearchModeKeyword, OwnerID: owner, Limit: 1,
			})
			require.NoError(t, err)
			require.Len(t, got.Items, 1)
			pair := got.Items[0]
			require.Equal(t, "Which ticket?", pair.QueryContent)
			require.Equal(t, "Ticket ABC123", pair.AnswerContent)
			require.True(t, start.Equal(pair.CreatedAt), "exchange started at %s, got %s", start, pair.CreatedAt)
			require.Equal(t, "keyword", pair.MatchType)
		})
	}
}
