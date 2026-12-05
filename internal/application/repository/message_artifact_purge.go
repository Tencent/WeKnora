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
