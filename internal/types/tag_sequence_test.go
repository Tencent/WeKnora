package types

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func openTagSequenceDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	return db
}

func applyTagSequenceMigration(t *testing.T, db *gorm.DB, direction string) {
	t.Helper()
	migration, err := os.ReadFile("../../migrations/sqlite/000056_knowledge_tag_seq_ids." + direction + ".sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
}

func createSequenceTag(t *testing.T, db *gorm.DB, name string, seqID int64) *KnowledgeTag {
	t.Helper()
	tag := &KnowledgeTag{ID: name, TenantID: 1, KnowledgeBaseID: "kb", Name: name, SeqID: seqID}
	require.NoError(t, db.Create(tag).Error)
	return tag
}

func TestKnowledgeTagSequenceSurvivesDeletion(t *testing.T) {
	for _, deleteAll := range []bool{false, true} {
		t.Run(fmt.Sprintf("all=%v", deleteAll), func(t *testing.T) {
			db := openTagSequenceDB(t, filepath.Join(t.TempDir(), "tags.db"))
			require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
			applyTagSequenceMigration(t, db, "up")
			first := createSequenceTag(t, db, "first", 0)
			last := createSequenceTag(t, db, "last", 0)
			require.Greater(t, last.SeqID, first.SeqID)
			require.NoError(t, db.Delete(last).Error)
			if deleteAll {
				require.NoError(t, db.Delete(first).Error)
			}
			replacement := createSequenceTag(t, db, "replacement", 0)
			require.Greater(t, replacement.SeqID, last.SeqID)
			stale := db.Where("seq_id = ?", last.SeqID).Delete(&KnowledgeTag{})
			require.NoError(t, stale.Error)
			require.Zero(t, stale.RowsAffected)
			var persisted KnowledgeTag
			require.NoError(t, db.First(&persisted, "id = ?", replacement.ID).Error)
		})
	}
}

func TestKnowledgeTagSequenceSurvivesReopenAndExplicitIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tags.db")
	db := openTagSequenceDB(t, path)
	require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
	applyTagSequenceMigration(t, db, "up")
	explicit := createSequenceTag(t, db, "explicit", 700)
	require.Equal(t, int64(700), explicit.SeqID)
	require.NoError(t, db.Delete(explicit).Error)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, sqlDB.Close())

	reopened := openTagSequenceDB(t, path)
	low := createSequenceTag(t, reopened, "low-explicit", 50)
	require.Equal(t, int64(50), low.SeqID)
	require.NoError(t, reopened.Delete(low).Error)
	next := createSequenceTag(t, reopened, "next", 0)
	require.Equal(t, int64(701), next.SeqID)
}

func TestKnowledgeTagSequenceMigrationSeedsExistingIDsAndRollsBack(t *testing.T) {
	db := openTagSequenceDB(t, filepath.Join(t.TempDir(), "tags.db"))
	require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
	require.NoError(t, db.Exec(`INSERT INTO knowledge_tags
		(id, tenant_id, knowledge_base_id, name, seq_id) VALUES ('legacy', 1, 'kb', 'legacy', 900)`).Error)
	applyTagSequenceMigration(t, db, "up")
	require.NoError(t, db.Exec("DELETE FROM knowledge_tags WHERE id = 'legacy'").Error)
	next := createSequenceTag(t, db, "next", 0)
	require.Equal(t, int64(901), next.SeqID)
	applyTagSequenceMigration(t, db, "down")
	require.False(t, db.Migrator().HasTable("knowledge_tag_seq_ids"))
	var existing KnowledgeTag
	require.NoError(t, db.First(&existing, "id = ?", next.ID).Error)
	applyTagSequenceMigration(t, db, "up")
	after := createSequenceTag(t, db, "after-reapply", 0)
	require.Greater(t, after.SeqID, next.SeqID)
}

func TestKnowledgeTagSequenceRollsBackWithFailedInsert(t *testing.T) {
	db := openTagSequenceDB(t, filepath.Join(t.TempDir(), "tags.db"))
	require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
	applyTagSequenceMigration(t, db, "up")
	first := createSequenceTag(t, db, "same-id", 0)
	duplicate := &KnowledgeTag{ID: first.ID, TenantID: 1, KnowledgeBaseID: "kb", Name: "duplicate"}
	require.Error(t, db.Create(duplicate).Error)
	next := createSequenceTag(t, db, "next", 0)
	require.Equal(t, first.SeqID+1, next.SeqID)
}

func TestKnowledgeTagSequenceOuterTransactionRollback(t *testing.T) {
	db := openTagSequenceDB(t, filepath.Join(t.TempDir(), "tags.db"))
	require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
	applyTagSequenceMigration(t, db, "up")
	first := createSequenceTag(t, db, "first", 0)
	rollback := errors.New("rollback test transaction")
	err := db.Transaction(func(tx *gorm.DB) error {
		tag := &KnowledgeTag{ID: "rolled-back", TenantID: 1, KnowledgeBaseID: "kb", Name: "rolled-back", SeqID: 700}
		if err := tx.Create(tag).Error; err != nil {
			return err
		}
		return rollback
	})
	require.ErrorIs(t, err, rollback)
	next := createSequenceTag(t, db, "next", 0)
	require.Equal(t, first.SeqID+1, next.SeqID)
}

func TestKnowledgeTagSequenceIndependentConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tags.db")
	db := openTagSequenceDB(t, path)
	require.NoError(t, db.Exec("PRAGMA journal_mode=WAL").Error)
	require.NoError(t, db.AutoMigrate(&KnowledgeTag{}))
	applyTagSequenceMigration(t, db, "up")
	connections := []*gorm.DB{openTagSequenceDB(t, path), openTagSequenceDB(t, path), openTagSequenceDB(t, path)}
	type result struct {
		seqID int64
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, len(connections))
	for i, connection := range connections {
		go func() {
			<-start
			tag := &KnowledgeTag{
				ID: fmt.Sprintf("concurrent-%d", i), TenantID: 1, KnowledgeBaseID: "kb", Name: fmt.Sprintf("tag-%d", i),
			}
			err := connection.Create(tag).Error
			results <- result{seqID: tag.SeqID, err: err}
		}()
	}
	close(start)
	ids := make(map[int64]bool)
	for range connections {
		result := <-results
		require.NoError(t, result.err)
		require.False(t, ids[result.seqID], "committed IDs must be distinct")
		ids[result.seqID] = true
	}
	next := createSequenceTag(t, db, "next", 0)
	require.Equal(t, int64(len(connections)+1), next.SeqID)
}
