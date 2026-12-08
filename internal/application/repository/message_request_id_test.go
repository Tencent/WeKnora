package repository

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestClientTurnCreatesOneAtomicPair(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	sql, err := os.ReadFile("../../../migrations/sqlite/000060_client_turn_receipts.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(sql)).Error)
	ctx := context.Background()
	const id = "miko-turn-9bcf6710-c6f1-4825-b73f-b2c68202af12"
	pair := func(session string) (*types.Message, *types.Message) {
		return &types.Message{SessionID: session, RequestID: id, Role: "user"},
			&types.Message{SessionID: session, RequestID: id, Role: "assistant"}
	}
	user, assistant := pair("first")
	require.NoError(t, repo.CreateClientTurn(ctx, user, assistant))
	got, err := repo.FindClientTurn(ctx, "first", id)
	require.NoError(t, err)
	require.Equal(t, assistant.ID, got)
	other, err := repo.FindClientTurn(ctx, "second", id)
	require.NoError(t, err)
	require.Empty(t, other)

	repeatUser, repeatAssistant := pair("first")
	require.ErrorIs(t, repo.CreateClientTurn(ctx, repeatUser, repeatAssistant), types.ErrClientTurnExists)
	partialUser, partialAssistant := pair("second")
	_, err = repo.CreateMessage(ctx, partialUser)
	require.NoError(t, err)
	require.ErrorIs(t, repo.CreateClientTurn(ctx, partialUser, partialAssistant), types.ErrClientTurnExists)
	other, err = repo.FindClientTurn(ctx, "second", id)
	require.NoError(t, err)
	require.Empty(t, other)
}

func TestExpiredClientTurnCannotOverwriteRecovery(t *testing.T) {
	repo, _ := newMessageRepositoryForForkTest(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	deadline := now.Add(30 * time.Second)
	user := &types.Message{SessionID: "session", Role: "user", Content: "question"}
	assistant := &types.Message{SessionID: "session", Role: "assistant", ClientTurnLeaseUntil: &deadline}
	require.NoError(t, repo.CreateClientTurn(ctx, user, assistant))

	renewed, err := repo.RenewClientTurn(ctx, assistant.SessionID, assistant.ID, now.Add(8*time.Second), deadline.Add(8*time.Second))
	require.NoError(t, err)
	require.True(t, renewed)
	expired, err := repo.ExpireClientTurn(ctx, assistant.SessionID, assistant.ID, deadline)
	require.NoError(t, err)
	require.False(t, expired, "a reader that saw the previous expiry cannot fail a renewed worker")
	expired, err = repo.ExpireClientTurn(ctx, "other-session", assistant.ID, deadline.Add(time.Minute))
	require.NoError(t, err)
	require.False(t, expired)
	expired, err = repo.ExpireClientTurn(ctx, assistant.SessionID, assistant.ID, deadline.Add(8*time.Second))
	require.NoError(t, err)
	require.True(t, expired)

	assistant.IsCompleted = true
	assistant.Content = "answer from an outdated worker"
	require.ErrorIs(t, repo.UpdateMessage(ctx, assistant), types.ErrClientTurnLeaseLost)
	fresh, err := repo.GetMessage(ctx, assistant.SessionID, assistant.ID)
	require.NoError(t, err)
	require.True(t, fresh.IsCompleted)
	require.Equal(t, types.MessageRunStateFailed, fresh.RunState)
	require.Empty(t, fresh.Content)
	require.Nil(t, fresh.ClientTurnLeaseUntil)
}

func TestClientTurnReleasesLeaseWhenItWaitsForInput(t *testing.T) {
	repo, _ := newMessageRepositoryForForkTest(t)
	expiredAt := time.Now().Add(-time.Second).UTC()
	user := &types.Message{SessionID: "session", Role: "user"}
	assistant := &types.Message{SessionID: "session", Role: "assistant", ClientTurnLeaseUntil: &expiredAt}
	require.NoError(t, repo.CreateClientTurn(t.Context(), user, assistant))
	assistant.RunState = types.MessageRunStateAwaitingInput
	require.NoError(t, repo.UpdateMessage(t.Context(), assistant))
	expired, err := repo.ExpireClientTurn(t.Context(), assistant.SessionID, assistant.ID, time.Now().UTC())
	require.NoError(t, err)
	require.False(t, expired)
	stored, err := repo.GetMessage(t.Context(), assistant.SessionID, assistant.ID)
	require.NoError(t, err)
	require.False(t, stored.IsCompleted)
	require.Equal(t, types.MessageRunStateAwaitingInput, stored.RunState)
	require.Nil(t, stored.ClientTurnLeaseUntil)
}

func TestGetMessagesByRequestIDsStaysInsideSession(t *testing.T) {
	repo, db := newMessageRepositoryForForkTest(t)
	require.NoError(t, db.AutoMigrate(&types.Session{}))
	ctx := context.Background()
	at := time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)

	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).
		Create(&types.Session{ID: "parent", TenantID: 1}).Error)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Session{ID: "fork", TenantID: 1}).Error)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
		ID: "p-u", SessionID: "parent", RequestID: "req", Role: "user", CreatedAt: at,
	}).Error)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
		ID: "p-a", SessionID: "parent", RequestID: "req", Role: "assistant", CreatedAt: at.Add(time.Second),
	}).Error)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
		ID: "f-u", SessionID: "fork", RequestID: "req", Role: "user", CreatedAt: at,
	}).Error)
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&types.Message{
		ID: "f-a", SessionID: "fork", RequestID: "req", Role: "assistant", CreatedAt: at.Add(time.Second),
	}).Error)

	got, err := repo.GetMessagesByRequestIDs(ctx, "fork", []string{"req"})
	require.NoError(t, err)
	require.Equal(t, []string{"f-u", "f-a"}, messageIDsFromWithSession(got))

	empty, err := repo.GetMessagesByRequestIDs(ctx, "", []string{"req"})
	require.NoError(t, err)
	require.Empty(t, empty)
}

func messageIDsFromWithSession(messages []*types.MessageWithSession) []string {
	ids := make([]string, 0, len(messages))
	for _, m := range messages {
		if m != nil {
			ids = append(ids, m.ID)
		}
	}
	return ids
}
