package repository

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

type sessionSecretRepository struct {
	db *gorm.DB
}

// NewSessionSecretRepository creates a repository backed by GORM.
func NewSessionSecretRepository(db *gorm.DB) interfaces.SessionSecretRepository {
	return &sessionSecretRepository{db: db}
}

// Workspace deletion leaves the session rows in place. Use the same check on
// reads and sweeps so a retired workspace stops supplying secrets immediately.
const liveSession = `EXISTS (
	SELECT 1 FROM sessions JOIN tenants ON tenants.id = sessions.tenant_id
	WHERE sessions.id = session_secrets.session_id AND sessions.tenant_id = session_secrets.tenant_id
	AND sessions.user_id <> '' AND sessions.deleted_at IS NULL AND tenants.deleted_at IS NULL
)`

func (r *sessionSecretRepository) Upsert(ctx context.Context, secret *types.SessionSecret) error {
	row := *secret
	row.ExpiresAt = normalizeTimePtrUTC(row.ExpiresAt)
	row.CreatedAt = normalizeTimeUTC(row.CreatedAt)
	row.UpdatedAt = normalizeTimeUTC(row.UpdatedAt)
	err := r.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "session_id"}, {Name: "name"}},
		DoUpdates: clause.AssignmentColumns([]string{"tenant_id", "secret_encrypted", "expires_at", "updated_at"}),
	}).Create(&row).Error
	if err != nil {
		return fmt.Errorf("save session secret: %w", err)
	}
	return nil
}

func (r *sessionSecretRepository) Delete(ctx context.Context, sessionID, name string) (bool, error) {
	res := r.db.WithContext(ctx).Where("session_id = ? AND name = ?", sessionID, name).
		Delete(&types.SessionSecret{})
	if res.Error != nil {
		return false, fmt.Errorf("delete session secret: %w", res.Error)
	}
	return res.RowsAffected > 0, nil
}

func (r *sessionSecretRepository) Find(
	ctx context.Context, tenantID uint64, sessionID string, names []string, now time.Time,
) ([]*types.SessionSecret, error) {
	q := r.db.WithContext(ctx).
		Where("tenant_id = ? AND session_id = ?", tenantID, sessionID).
		Where("expires_at IS NULL OR expires_at > ?", now.UTC()).
		Where(liveSession)
	if len(names) > 0 {
		q = q.Where("name IN ?", names)
	}
	var secrets []*types.SessionSecret
	if err := q.Order("name ASC").Find(&secrets).Error; err != nil {
		return nil, fmt.Errorf("find session secrets: %w", err)
	}
	return secrets, nil
}

func (r *sessionSecretRepository) Purge(ctx context.Context, now time.Time) (int64, error) {
	res := r.db.WithContext(ctx).
		Where("(expires_at IS NOT NULL AND expires_at <= ?) OR NOT "+liveSession, now.UTC()).
		Delete(&types.SessionSecret{})
	if res.Error != nil {
		return 0, fmt.Errorf("purge session secrets: %w", res.Error)
	}
	return res.RowsAffected, nil
}
