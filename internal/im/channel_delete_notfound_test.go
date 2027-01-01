package im

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestDeleteChannelMissingReturnsSentinel(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	const schema = `CREATE TABLE im_channels (
		id TEXT PRIMARY KEY, tenant_id INTEGER, deleted_at DATETIME)`
	require.NoError(t, db.Exec(schema).Error)

	s := &Service{db: db}
	err = s.DeleteChannel("missing", 1)
	require.ErrorIs(t, err, ErrChannelNotFound)
}
