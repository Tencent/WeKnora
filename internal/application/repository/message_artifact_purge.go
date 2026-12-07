package repository

import (
	"context"
	"errors"
	"strings"

	apperrors "github.com/Tencent/WeKnora/internal/errors"
	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

// ListDeletedEmbedArtifacts deliberately reads soft-deleted sessions and messages.
// Ordinary artifact loaders hide those rows and would leave their blobs unreachable.
func (r *messageRepository) ListDeletedEmbedArtifacts(
	ctx context.Context, tenantID uint64, sessionID string, after types.ArtifactPurgeCursor, limit int,
) ([]types.MessageArtifactRecord, error) {
	var session types.Session
	err := r.db.WithContext(ctx).Unscoped().
		Where("tenant_id = ? AND id = ? AND deleted_at IS NOT NULL", tenantID, sessionID).
		First(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, apperrors.ErrSessionNotFound
	}
	if err != nil {
		return nil, err
	}
	legacyEmbed := session.OwnerAuthSource == "" &&
		strings.HasPrefix(session.Description, types.EmbedSessionMarkerPrefix)
	if session.OwnerAuthSource != types.AuthSourceEmbed && !legacyEmbed {
		return nil, apperrors.ErrSessionNotFound
	}
	query := r.db.WithContext(ctx).Where("session_id = ?", sessionID)
	if after.MessageID != "" {
		query = query.Where("message_id > ? OR (message_id = ? AND position > ?)",
			after.MessageID, after.MessageID, after.Position)
	}
	var rows []types.MessageArtifactRecord
	err = query.Order("message_id ASC, position ASC").Limit(limit).Find(&rows).Error
	return rows, err
}

func (r *messageRepository) ListDeletedEmbedSessions(
	ctx context.Context, afterID string, limit int,
) ([]*types.Session, error) {
	var sessions []*types.Session
	// Completed objects leave the active catalog, so old, already-collected
	// sessions cannot consume every subsequent batch's processing budget.
	pending := r.db.Table("message_artifacts ma").Select("1").
		Joins("JOIN resources resource ON resource.handle = SUBSTR(ma.url, ?)", len(types.ResourceScheme)+1).
		Where("ma.session_id = sessions.id AND resource.tenant_id = sessions.tenant_id").
		Where("ma.url LIKE ? AND resource.state = ? AND resource.deleted_at IS NULL",
			types.ResourceScheme+"%", types.ResourceStateActive)
	err := r.db.WithContext(ctx).Unscoped().Model(&types.Session{}).
		Select("id, tenant_id").Where("deleted_at IS NOT NULL AND id > ?", afterID).
		Where("owner_auth_source = ? OR (owner_auth_source = '' AND SUBSTR(description, 1, ?) = ?)",
			types.AuthSourceEmbed, len(types.EmbedSessionMarkerPrefix), types.EmbedSessionMarkerPrefix).
		Where("EXISTS (?)", pending).
		Order("id ASC").Limit(limit).Find(&sessions).Error
	return sessions, err
}
