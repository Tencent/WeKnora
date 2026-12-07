package repository

import (
	"context"
	"strings"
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

func TestListDeletedEmbedSessionsUsesExactMarkerAndStableCursor(t *testing.T) {
	db := newArtifactTestDB(t).Session(&gorm.Session{SkipHooks: true})
	require.NoError(t, db.AutoMigrate(&types.StoredResource{}))
	at := gorm.DeletedAt{Time: time.Now(), Valid: true}
	for _, s := range []*types.Session{
		{ID: "a", TenantID: 7, OwnerAuthSource: types.AuthSourceEmbed, DeletedAt: at},
		{ID: "b", TenantID: 8, Description: types.EmbedSessionMarkerPrefix + "ch", DeletedAt: at},
		{ID: "c", TenantID: 7, Description: "embedXchannel:ch", DeletedAt: at},
		{
			ID: "d", TenantID: 7, OwnerAuthSource: "web",
			Description: types.EmbedSessionMarkerPrefix + "ch", DeletedAt: at,
		},
		{ID: "e", TenantID: 7, OwnerAuthSource: types.AuthSourceEmbed},
		{ID: "f", TenantID: 7, OwnerAuthSource: types.AuthSourceEmbed, DeletedAt: at},
	} {
		require.NoError(t, db.Create(s).Error)
		state := types.ResourceStateActive
		if s.ID == "f" {
			state = types.ResourceStateDeleted
		}
		handle := strings.Repeat(s.ID, types.ResourceHandleLength)
		require.NoError(t, db.Create(&types.StoredResource{
			ID: s.ID, TenantID: s.TenantID,
			Handle: handle, State: state,
		}).Error)
		require.NoError(t, db.Create(&types.MessageArtifactRecord{
			ID: s.ID, MessageID: s.ID,
			SessionID: s.ID, URL: types.BuildResourcePath(handle),
		}).Error)
	}
	repo := NewMessageRepository(db)
	first, err := repo.ListDeletedEmbedSessions(t.Context(), "", 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	require.Equal(t, "a", first[0].ID)
	next, err := repo.ListDeletedEmbedSessions(t.Context(), first[0].ID, 50)
	require.NoError(t, err)
	require.Len(t, next, 1)
	require.Equal(t, "b", next[0].ID)
	require.EqualValues(t, 8, next[0].TenantID)
}
