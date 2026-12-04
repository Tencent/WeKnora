package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestSourceStagingRecoveryPrivateOwnerLockPostgres(t *testing.T) {
	db := syncdb.Open(t, "postgres")
	require.NoError(t, db.Exec(
		"CREATE TABLE feishu_private_kbs(kb_id text PRIMARY KEY,owner_id text NOT NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO feishu_private_kbs VALUES('private-kb','owner-A')").Error)
	publication := db.Begin()
	require.NoError(t, publication.Error)
	defer publication.Rollback()
	store := NewFeishuLegacyStore(publication)
	require.NoError(t, store.lockStagingPrivateOwner(context.Background(), "private-kb", "owner-A"))
	var publicationPID, updaterPID int
	require.NoError(t, publication.Raw("SELECT pg_backend_pid()").Scan(&publicationPID).Error)
	// A real concurrent owner UPDATE on a second PostgreSQL backend must time
	// out while the positive owner fact is held, even without changing kb_id.
	err := db.Transaction(func(updater *gorm.DB) error {
		if err := updater.Raw("SELECT pg_backend_pid()").Scan(&updaterPID).Error; err != nil {
			return err
		}
		if err := updater.Exec("SET LOCAL lock_timeout='200ms'").Error; err != nil {
			return err
		}
		return updater.Exec(
			"UPDATE feishu_private_kbs SET owner_id='owner-B' WHERE kb_id='private-kb'").Error
	})
	require.NotEqual(t, publicationPID, updaterPID, "the owner update must use a distinct database connection")
	var state interface{ SQLState() string }
	require.ErrorAs(t, err, &state)
	require.Equal(t, "55P03", state.SQLState(), "owner UPDATE must be blocked by the publication's SHARE lock")
	require.NoError(t, publication.Commit().Error)
	require.NoError(t, db.Exec(
		"UPDATE feishu_private_kbs SET owner_id='owner-B' WHERE kb_id='private-kb'").Error)
	var owner string
	require.NoError(t, db.Raw("SELECT owner_id FROM feishu_private_kbs WHERE kb_id='private-kb'").Scan(&owner).Error)
	require.Equal(t, "owner-B", owner)
	err = NewFeishuLegacyStore(db).lockStagingPrivateOwner(context.Background(), "private-kb", "owner-A")
	require.ErrorIs(t, err, ErrLegacyVersionFence, "a later check must reject the former private owner")
	// Ordinary KBs acquire no fictitious private owner; this helper is a read.
	require.NoError(t, NewFeishuLegacyStore(db).lockStagingPrivateOwner(
		context.Background(), "ordinary-kb-without-marker", "source-manager"))
	var count int64
	require.NoError(t, db.Table("feishu_private_kbs").Count(&count).Error)
	require.Equal(t, int64(1), count)
}
