package types

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// This contract uses only the existing public guard API so the SAME test can
// reproduce the ordinary-read defect on the unmodified baseline.
func TestEvaluationCorpusOrdinaryReadBoundary(t *testing.T) {
	for _, test := range []struct {
		name  string
		query func(*testing.T, *gorm.DB) error
	}{
		{"typed-list", func(t *testing.T, db *gorm.DB) error {
			var ids []string
			err := db.Table("knowledge_bases AS kb").Where("kb.id='new'").Pluck("kb.id", &ids).Error
			require.Empty(t, ids, "reserved type remains private independently of temporary/list flags")
			return err
		}},
		{"retained-history-list", func(t *testing.T, db *gorm.DB) error {
			var ids []string
			err := db.Table("knowledge_bases").Where("id='retained'").Pluck("id", &ids).Error
			require.Empty(t, ids, "failed historical run association protects its retained corpus")
			return err
		}},
		{"typed-known-id", func(t *testing.T, db *gorm.DB) error {
			require.ErrorIs(t, CheckPrivateKBRead(db, "", "new"), ErrPrivateKnowledgeBase)
			return nil
		}},
		{"retained-known-id", func(t *testing.T, db *gorm.DB) error {
			require.ErrorIs(t, CheckPrivateKBRead(db, "", "retained"), ErrPrivateKnowledgeBase)
			return nil
		}},
		{"chunk-projection", func(t *testing.T, db *gorm.DB) error {
			var ids []string
			err := db.Table("chunks AS c").Order("id").Pluck("id", &ids).Error
			require.Equal(t, []string{"public-c"}, ids)
			return err
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "boundary.db")), &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = pool.Close() })
			for _, statement := range []string{
				"CREATE TABLE knowledge_bases(id TEXT PRIMARY KEY,tenant_id INTEGER,type TEXT,is_temporary BOOLEAN)",
				"CREATE TABLE feishu_private_kbs(kb_id TEXT PRIMARY KEY,owner_id TEXT)",
				"CREATE TABLE evaluation_runs(tenant_id INTEGER,kb_id TEXT)",
				"CREATE TABLE chunks(id TEXT PRIMARY KEY,knowledge_base_id TEXT)",
				"INSERT INTO knowledge_bases VALUES('public',1,'document',false),('new',1,'evaluation',false)," +
					"('retained',1,'document',false)",
				"INSERT INTO evaluation_runs VALUES(1,'retained')",
				"INSERT INTO chunks VALUES('public-c','public'),('new-c','new'),('retained-c','retained')",
			} {
				require.NoError(t, db.Exec(statement).Error)
			}
			db = EnablePrivateKBGuards(db).WithContext(context.Background())
			require.NoError(t, test.query(t, db))
		})
	}
}
