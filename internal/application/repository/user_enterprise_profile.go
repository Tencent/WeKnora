package repository

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
)

func (r *userRepository) ListEnterpriseUsers(
	ctx context.Context,
	search string,
	offset, limit int,
) ([]types.EnterpriseUser, int64, error) {
	rows := []types.EnterpriseUser{}
	base := r.db.WithContext(ctx).
		Table("users AS u").
		Joins("LEFT JOIN user_enterprise_profiles p ON p.user_id = u.id").
		Where("u.deleted_at IS NULL")
	if search != "" {
		pattern := "%" + strings.ToLower(search) + "%"
		base = base.Where(`LOWER(u.username) LIKE ? OR LOWER(u.email) LIKE ? OR LOWER(p.real_name) LIKE ?
 OR LOWER(p.xm_name) LIKE ? OR LOWER(p.rj_name) LIKE ?
 OR LOWER(p.org_unit_name) LIKE ? OR LOWER(p.org_unit_id) LIKE ?
 OR LOWER(p.org_unit_code) LIKE ? OR EXISTS (SELECT 1 FROM external_identities e
 WHERE e.user_id=u.id AND e.provider='sourceid' AND LOWER(e.employee_no) LIKE ?)`,
			pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern, pattern,
		)
	}
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := base.Select(`p.*, u.id AS user_id, u.username, u.email,
 COALESCE((SELECT e.employee_no FROM external_identities e
 WHERE e.user_id=u.id AND e.provider='sourceid'
 ORDER BY e.last_login_at DESC LIMIT 1),'') AS employee_no`).
		Order("u.created_at DESC, u.id ASC").Offset(offset).Limit(limit).Scan(&rows).Error
	return rows, total, err
}

// SyncEnterpriseProfile rechecks the exact verified identity and serializes
// updates on that binding. It never writes users, identity or permission data.
func (r *userRepository) SyncEnterpriseProfile(
	ctx context.Context,
	issuer, subject, userID string,
	claims map[string]interface{},
) error {
	patch := types.EnterpriseProfilePatch(claims)
	return r.db.WithContext(ctx).
		Session(&gorm.Session{Logger: gormlogger.Discard}).
		Transaction(func(tx *gorm.DB) error {
			var identity types.ExternalIdentity
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("provider = ? AND issuer = ? AND subject = ? AND user_id = ?",
					"sourceid", issuer, subject, userID).First(&identity).Error; err != nil {
				return errors.New("enterprise profile identity unavailable")
			}
			now := time.Now().UTC()
			profile := types.UserEnterpriseProfile{UserID: userID, LastSyncedAt: now}
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&profile).Error; err != nil {
				return err
			}
			var previous map[string]interface{}
			if err := tx.Table("user_enterprise_profiles").Clauses(clause.Locking{Strength: "UPDATE"}).
				Where("user_id = ?", userID).Take(&previous).Error; err != nil {
				return err
			}
			changed := []string{}
			updates := map[string]interface{}{"last_synced_at": now, "updated_at": now}
			for column, value := range patch {
				if previous[column] != value {
					updates[column] = value
					changed = append(changed, column)
				}
			}
			if err := tx.Model(&types.UserEnterpriseProfile{}).
				Where("user_id = ?", userID).Updates(updates).Error; err != nil {
				return err
			}
			if len(changed) > 0 {
				sort.Strings(changed)
				if err := tx.Table("user_enterprise_profile_audits").Create(map[string]interface{}{
					"id": uuid.NewString(), "user_id": userID,
					"changed_fields": strings.Join(changed, ","), "created_at": now,
				}).Error; err != nil {
					return err
				}
			}
			return tx.Table("user_enterprise_profile_sync_failures").
				Where("user_id = ?", userID).
				Delete(map[string]interface{}{}).
				Error
		})
}

// RecordEnterpriseProfileFailure contains no claims or adapter error strings.
// A subsequent successful OA login compensates and clears the outstanding row.
func (r *userRepository) RecordEnterpriseProfileFailure(ctx context.Context, userID string) error {
	return r.db.WithContext(ctx).
		Session(&gorm.Session{Logger: gormlogger.Discard}).
		Table("user_enterprise_profile_sync_failures").
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "user_id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"last_failed_at": time.Now().UTC(),
				"attempts":       gorm.Expr("user_enterprise_profile_sync_failures.attempts + 1"),
			}),
		}).
		Create(map[string]interface{}{"user_id": userID, "last_failed_at": time.Now().UTC(), "attempts": 1}).
		Error
}
