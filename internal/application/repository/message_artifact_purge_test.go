package repository

import (
	"context"
	"testing"
	"time"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestListDeletedEmbedArtifactsRejectsWrongTenantLiveAndWebSessions(t *testing.T) {
	db := newArtifactTestDB(t).Session(&gorm.Session{SkipHooks: true})
	repo := NewMessageRepository(db)
	deleted := gorm.DeletedAt{Time: time.Now(), Valid: true}
	for _, s := range []*types.Session{
		{ID: "embed", TenantID: 7, Description: types.EmbedSessionMarkerPrefix + "channel", DeletedAt: deleted},
		{ID: "live", TenantID: 7, OwnerAuthSource: types.AuthSourceEmbed},
		{ID: "web", TenantID: 7, DeletedAt: deleted},
		{ID: "lookalike", TenantID: 7, Description: "embedXchannel:channel", DeletedAt: deleted},
		{
			ID: "web-marker", TenantID: 7, OwnerAuthSource: "web",
			Description: types.EmbedSessionMarkerPrefix + "channel", DeletedAt: deleted,
		},
	} {
		require.NoError(t, db.Create(s).Error)
	}
	for _, tc := range []struct {
		tenant uint64
		id     string
	}{{8, "embed"}, {7, "live"}, {7, "web"}, {7, "missing"}, {7, "lookalike"}, {7, "web-marker"}} {
		_, err := repo.ListDeletedEmbedArtifacts(
			context.Background(), tc.tenant, tc.id, types.ArtifactPurgeCursor{}, 201,
		)
		require.ErrorIs(t, err, apperrors.ErrSessionNotFound)
	}
}

func TestListDeletedEmbedArtifactsIncludesDeletedMessagesAndPaginates(t *testing.T) {
	db := newArtifactTestDB(t).Session(&gorm.Session{SkipHooks: true})
	repo := NewMessageRepository(db)
	at := time.Now()
	require.NoError(t, db.Create(&types.Session{
		ID: "s", TenantID: 7, Description: types.EmbedSessionMarkerPrefix + "channel",
		DeletedAt: gorm.DeletedAt{Time: at, Valid: true},
	}).Error)
	require.NoError(t, db.Create(&types.Message{
		ID: "m1", SessionID: "s", Role: "assistant", DeletedAt: gorm.DeletedAt{Time: at, Valid: true},
	}).Error)
	rows := []types.MessageArtifactRecord{
		{ID: "row-z", SessionID: "s", MessageID: "m1", Position: 0, URL: "resource://a"},
		{ID: "row-a", SessionID: "s", MessageID: "m1", Position: 1, URL: "resource://b", DeletedAt: &at},
		{ID: "row-b", SessionID: "other", MessageID: "m2", URL: "resource://c"},
	}
	require.NoError(t, db.Create(&rows).Error)
	first, err := repo.ListDeletedEmbedArtifacts(context.Background(), 7, "s", types.ArtifactPurgeCursor{}, 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, "row-z", first[0].ID)
	next, err := repo.ListDeletedEmbedArtifacts(context.Background(), 7, "s", types.ArtifactPurgeCursor{
		MessageID: "m1", Position: 0,
	}, 201)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.Equal(t, "row-a", next[0].ID)
	require.NotNil(t, next[0].DeletedAt)
}
