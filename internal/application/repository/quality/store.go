// Package quality stores tenant-local quality data. It never needs the
// session transcript, model credentials or a raw embedding.
package quality

import (
	"context"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store {
	// Don't interpolate explicitly shared text into SQL error/slow-query logs.
	return &Store{db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})}
}

func (s *Store) DB(ctx context.Context) *gorm.DB { return s.db.WithContext(ctx) }

func NewRow(t uint64) Row { return Row{TenantID: t, ID: uuid.NewString(), Version: 1} }

func Scoped(tx *gorm.DB, t uint64) *gorm.DB          { return tx.Where("tenant_id = ?", t) }
func ByID(tx *gorm.DB, t uint64, id string) *gorm.DB { return Scoped(tx, t).Where("id = ?", id) }

func CAS(tx *gorm.DB, model any, r Row, changes map[string]any) *gorm.DB {
	changes["version"] = r.Version + 1
	changes["updated_at"] = time.Now().UTC()
	return ByID(tx.Model(model), r.TenantID, r.ID).Where("version = ?", r.Version).Updates(changes)
}

// LiveAnswers is also used on *reads* of derived content. A soft delete
// must take effect without waiting for asynchronous erasure.
func LiveAnswers(tx *gorm.DB, t uint64) *gorm.DB {
	return Turns(tx, t).Where("m.is_completed AND COALESCE(m.run_state, '') = ''")
}
func Turns(tx *gorm.DB, t uint64) *gorm.DB {
	return tx.Table("messages AS m").
		Joins("JOIN sessions AS s ON s.id = m.session_id").
		Joins("JOIN tenants AS t ON t.id = s.tenant_id").
		Where("s.tenant_id = ? AND s.deleted_at IS NULL AND t.deleted_at IS NULL AND m.deleted_at IS NULL", t).
		Where("m.role = 'assistant'").
		Where("COALESCE(s.kind, '') = '' AND COALESCE(s.user_id, '') <> ''")
}
