package repository

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestWikiFinalizeBatchPostgres(t *testing.T) {
	dsn := os.Getenv("WIKI_FINALIZE_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("isolated Wiki finalize PostgreSQL fixture not configured")
	}
	parsed, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	loopback := []string{"localhost", "127.0.0.1", "::1"}
	require.Contains(t, loopback, parsed.Host)
	for _, fallback := range parsed.Fallbacks {
		require.Contains(t, loopback, fallback.Host)
	}
	require.Equal(t, "wiki_regression", parsed.Database, "refuse a business database")
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := admin.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	schema := "wiki_finalize_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() { require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error) })
	separator := " "
	if strings.Contains(dsn, "://") {
		separator = "?"
		if strings.Contains(dsn, "?") {
			separator = "&"
		}
	}
	db, err := gorm.Open(postgres.Open(dsn+separator+"search_path="+schema), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.Exec("CREATE TABLE tenants (id BIGINT PRIMARY KEY, deleted_at TIMESTAMPTZ)").Error)
	require.NoError(t, db.Exec("CREATE TABLE knowledge_bases "+
		"(id TEXT PRIMARY KEY, tenant_id BIGINT NOT NULL, deleted_at TIMESTAMPTZ)").Error)
	require.NoError(t, db.Exec("INSERT INTO tenants(id) VALUES(1)").Error)
	require.NoError(t, db.Exec("INSERT INTO knowledge_bases(id,tenant_id) VALUES('kb',1)").Error)
	require.NoError(t, db.AutoMigrate(&types.TaskPendingOp{}))
	guard := NewTaskPendingOpsRepository(db).(interfaces.TaskPendingOpsKnowledgeBaseBatchGuard)
	rows := func() []*types.TaskPendingOp {
		ops := make([]*types.TaskPendingOp, 250)
		for i := range ops {
			ops[i] = makePendingOp(
				types.TypeWikiFinalize, types.TaskScopeKnowledgeBase, "kb", "slug", fmt.Sprintf("slug-%d", i), nil,
			)
		}
		return ops
	}
	require.NoError(t, db.Exec(`CREATE FUNCTION reject_finalize() RETURNS trigger AS $$
 BEGIN IF NEW.dedup_key='slug-100' THEN RAISE EXCEPTION 'injected finalize failure'; END IF; RETURN NEW; END;
 $$ LANGUAGE plpgsql`).Error)
	require.NoError(t, db.Exec("CREATE TRIGGER reject_finalize BEFORE INSERT ON task_pending_ops "+
		"FOR EACH ROW EXECUTE FUNCTION reject_finalize()").Error)
	accepted, err := guard.EnqueueBatchIfKnowledgeBaseActive(context.Background(), rows())
	require.ErrorContains(t, err, "injected finalize failure")
	require.False(t, accepted)
	var count int64
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&count).Error)
	require.Zero(t, count, "failure in second SQL batch rolls back the first100 rows")
	require.NoError(t, db.Exec("DROP TRIGGER reject_finalize ON task_pending_ops").Error)
	accepted, err = guard.EnqueueBatchIfKnowledgeBaseActive(context.Background(), rows())
	require.NoError(t, err)
	require.True(t, accepted)
	require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&count).Error)
	require.EqualValues(t, 250, count)
	for _, statements := range [][]string{
		{"UPDATE knowledge_bases SET deleted_at=CURRENT_TIMESTAMP WHERE id='kb'"},
		{
			"UPDATE knowledge_bases SET deleted_at=NULL WHERE id='kb'",
			"UPDATE tenants SET deleted_at=CURRENT_TIMESTAMP WHERE id=1",
		},
	} {
		for _, statement := range statements {
			require.NoError(t, db.Exec(statement).Error)
		}
		accepted, err = guard.EnqueueBatchIfKnowledgeBaseActive(context.Background(), rows())
		require.NoError(t, err)
		require.False(t, accepted, "deleted KB or tenant cannot acquire convergence work")
		require.NoError(t, db.Model(&types.TaskPendingOp{}).Count(&count).Error)
		require.EqualValues(t, 250, count)
	}
}
