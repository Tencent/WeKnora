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

// Store provides context-bound access to the quality tables.
type Store struct{ db *gorm.DB }

// New creates a store without SQL payload logging.
func New(db *gorm.DB) *Store {
	// Don't interpolate explicitly shared text into SQL error/slow-query logs.
	return &Store{db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)})}
}

// DB binds cancellation to a query without adding an implicit tenant.
func (s *Store) DB(ctx context.Context) *gorm.DB { return s.db.WithContext(ctx) }

// NewRow allocates a tenant-local identifier at version one.
func NewRow(t uint64) Row { return Row{TenantID: t, ID: uuid.NewString(), Version: 1} }

// Scoped restricts a query to the given tenant.
func Scoped(tx *gorm.DB, t uint64) *gorm.DB { return tx.Where("tenant_id = ?", t) }

// ByID selects a row by both tenant and record ID.
func ByID(tx *gorm.DB, t uint64, id string) *gorm.DB { return Scoped(tx, t).Where("id = ?", id) }

// CAS advances the row version only if the expected version still matches.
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

// Turns joins assistant messages with their live sessions in one tenant.
func Turns(tx *gorm.DB, t uint64) *gorm.DB {
	return joinedTurns(tx, t).Where("COALESCE(s.user_id, '') <> ''")
}

// IMAnswers requires a live channel binding for sessions without a Web owner.
// IM messages can share an ownerless session. Bind both the live channel
// mapping and the verified original questioner's receipt in this query.
func IMAnswers(tx *gorm.DB, t uint64, channel, actor string) *gorm.DB {
	return joinedTurns(tx, t).Where("m.is_completed AND COALESCE(m.run_state, '') = ''").
		Where("EXISTS (?)", tx.Table("im_channel_sessions im").Select("1").
			Where("im.im_channel_id=? AND im.session_id=s.id AND im.tenant_id=s.tenant_id AND "+
				"im.deleted_at IS NULL", channel),
		).
		Where("EXISTS (?)", Scoped(tx.Model(&ChannelReceipt{}), t).Select("1").
			Where("channel_id=? AND actor_key=? AND session_id=s.id AND message_id=m.id AND expires_at>?",
				"im:"+channel, actor, time.Now().UTC()))
}

func joinedTurns(tx *gorm.DB, t uint64) *gorm.DB {
	return tx.Table("messages AS m").
		Joins("JOIN sessions AS s ON s.id = m.session_id").
		Joins("JOIN tenants AS t ON t.id = s.tenant_id").
		Where("s.tenant_id = ? AND s.deleted_at IS NULL AND t.deleted_at IS NULL AND m.deleted_at IS NULL", t).
		Where("m.role = 'assistant'").
		Where("COALESCE(s.kind, '') = ''")
}

type editCheckKey struct{}

// WithEditCheck attaches a precondition to the one resource write authorized
// by an approved change. The callback runs inside the revision transaction.
func WithEditCheck(ctx context.Context, check func(*gorm.DB) error) context.Context {
	return context.WithValue(ctx, editCheckKey{}, check)
}

// CheckEdit reruns the optional approval check on the transaction that
// will write the content. Regular resource edits have no quality dependency.
func CheckEdit(ctx context.Context, tx *gorm.DB) error {
	check, _ := ctx.Value(editCheckKey{}).(func(*gorm.DB) error)
	if check == nil {
		return nil
	}
	return check(tx.Session(&gorm.Session{NewDB: true, Logger: logger.Default.LogMode(logger.Silent)}))
}
