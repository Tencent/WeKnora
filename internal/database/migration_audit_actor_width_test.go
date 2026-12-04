package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	pgorm "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

const actorWidthMigration = "003059_audit_log_actor_width"

func auditActorMigrationSQL(t *testing.T, dialect, direction string) string {
	t.Helper()
	file := filepath.Join(sqliteRepoRoot(t), "migrations", dialect, actorWidthMigration+"."+direction+".sql")
	body, err := os.ReadFile(file)
	require.NoError(t, err)
	return string(body)
}

// This test never migrates, inserts into, or cleans a caller's public schema.
// Each case owns a fresh UUID schema on the explicitly enabled disposable DSN.
func actorWidthPostgresFixture(t *testing.T, legacy bool) (*sql.DB, *gorm.DB) {
	t.Helper()
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	require.NotEmpty(t, dsn, "mandatory isolated PostgreSQL DSN is missing")
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	schema := "audit_actor_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	require.Regexp(t, `^audit_actor_[a-f0-9]{32}$`, schema)
	_, err = db.Exec("CREATE SCHEMA " + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, cleanupErr := db.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE")
		require.NoError(t, cleanupErr)
	})
	_, err = db.Exec("SET search_path TO " + pq.QuoteIdentifier(schema))
	require.NoError(t, err)
	if legacy {
		for _, file := range []string{"000044_audit_log.up.sql", "000073_kb_activity_scope.up.sql"} {
			body, readErr := os.ReadFile(filepath.Join(sqliteRepoRoot(t), "migrations", "versioned", file))
			require.NoError(t, readErr)
			_, err = db.Exec(string(body))
			require.NoError(t, err)
		}
	}
	// The supplied connection uses lib/pq. Declaring the driver prevents GORM's
	// schema inspector from injecting pgx-only simple-protocol arguments.
	dbORM, err := gorm.Open(pgorm.New(pgorm.Config{Conn: db, DriverName: "postgres"}), &gorm.Config{})
	require.NoError(t, err)
	return db, dbORM
}

func actorWidthCapacity(t *testing.T, db *sql.DB) sql.NullInt64 {
	t.Helper()
	var capacity sql.NullInt64
	query := `SELECT character_maximum_length FROM information_schema.columns
		WHERE table_schema=current_schema() AND table_name='audit_logs' AND column_name='actor_user_id'`
	require.NoError(t, db.QueryRow(query).Scan(&capacity))
	return capacity
}

func insertActorWidthModel(db *gorm.DB, actor string) error {
	return db.Create(&types.AuditLog{
		TenantID: 991503, ActorUserID: actor, ActorRole: "editor",
		Action:  types.AuditAction("actor_width_fixture"),
		Outcome: types.AuditOutcome("success"), Details: types.JSON(`{"fixture":true}`),
	}).Error
}

func auditActorRows(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query("SELECT actor_user_id FROM audit_logs ORDER BY id")
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var actors []string
	for rows.Next() {
		var actor string
		require.NoError(t, rows.Scan(&actor))
		actors = append(actors, actor)
	}
	require.NoError(t, rows.Err())
	return actors
}

func TestPostgresAuditActorWidthPreservesProvenance(t *testing.T) {
	if os.Getenv("WEKNORA_REQUIRE_AUDIT_ACTOR_POSTGRES") != "1" {
		t.Skip("explicit isolated PostgreSQL actor-migration gate is not enabled")
	}
	const bare = "11111111-1111-4111-8111-111111111111"
	principals := []string{"mcp-" + bare, "embed-" + bare, strings.Repeat("x", 64)}
	require.Len(t, principals[0], 40)
	require.Len(t, principals[1], 42)

	t.Run("legacy_schema_rejects_then_upgrade_and_rollback_retain", func(t *testing.T) {
		db, orm := actorWidthPostgresFixture(t, true)
		require.EqualValues(t, 36, actorWidthCapacity(t, db).Int64)
		require.NoError(t, insertActorWidthModel(orm, bare))
		var overflow *pq.Error
		require.ErrorAs(t, insertActorWidthModel(orm, principals[0]), &overflow)
		require.Equal(t, pq.ErrorCode("22001"), overflow.Code, "reproduce actual legacy width rejection")
		require.Equal(t, []string{bare}, auditActorRows(t, db))

		_, err := db.Exec(auditActorMigrationSQL(t, "versioned", "up"))
		require.NoError(t, err)
		require.EqualValues(t, 64, actorWidthCapacity(t, db).Int64)
		for _, actor := range principals {
			require.NoError(t, insertActorWidthModel(orm, actor))
		}
		want := append([]string{bare}, principals...)
		require.Equal(t, want, auditActorRows(t, db))
		// Model metadata must not shrink the widened database on an ORM path.
		require.NoError(t, orm.AutoMigrate(&types.AuditLog{}))
		require.EqualValues(t, 64, actorWidthCapacity(t, db).Int64)
		require.Equal(t, want, auditActorRows(t, db))
		_, err = db.Exec(auditActorMigrationSQL(t, "versioned", "down"))
		require.NoError(t, err)
		require.EqualValues(t, 64, actorWidthCapacity(t, db).Int64)
		require.Equal(t, want, auditActorRows(t, db), "rollback must never truncate retained actors")
		_, err = db.Exec(auditActorMigrationSQL(t, "versioned", "up"))
		require.NoError(t, err)
		require.Equal(t, want, auditActorRows(t, db))
		var valid bool
		require.NoError(t, db.QueryRow(`SELECT i.indisvalid FROM pg_index i
			JOIN pg_class c ON c.oid=i.indexrelid JOIN pg_namespace n ON n.oid=c.relnamespace
			WHERE n.nspname=current_schema() AND c.relname='idx_audit_logs_actor'`).Scan(&valid))
		require.True(t, valid)
	})
	t.Run("new_model_schema_accepts_all_known_principals", func(t *testing.T) {
		db, orm := actorWidthPostgresFixture(t, false)
		require.NoError(t, orm.AutoMigrate(&types.AuditLog{}))
		for _, actor := range append([]string{bare}, principals...) {
			require.NoError(t, insertActorWidthModel(orm, actor))
		}
		require.EqualValues(t, 64, actorWidthCapacity(t, db).Int64)
		require.Equal(t, append([]string{bare}, principals...), auditActorRows(t, db))
	})
	for _, columnType := range []string{"VARCHAR(128)", "TEXT"} {
		t.Run("preserve_existing_"+columnType, func(t *testing.T) {
			db, _ := actorWidthPostgresFixture(t, true)
			_, err := db.Exec("ALTER TABLE audit_logs ALTER COLUMN actor_user_id TYPE " + columnType)
			require.NoError(t, err)
			wideActor := strings.Repeat("p", 80)
			_, err = db.Exec("INSERT INTO audit_logs(tenant_id, actor_user_id, action) VALUES($1,$2,$3)",
				991503, wideActor, "width_fixture")
			require.NoError(t, err)
			before := actorWidthCapacity(t, db)
			for _, direction := range []string{"up", "down"} {
				_, err = db.Exec(auditActorMigrationSQL(t, "versioned", direction))
				require.NoError(t, err)
				require.Equal(t, before, actorWidthCapacity(t, db))
				require.Equal(t, []string{wideActor}, auditActorRows(t, db))
			}
		})
	}
}

func TestSQLiteAuditActorWidthMarkerPreservesHistory(t *testing.T) {
	db := openSQLiteDB(t, filepath.Join(t.TempDir(), "audit.db"))
	_, err := db.Exec(`CREATE TABLE audit_logs(id INTEGER PRIMARY KEY, actor_user_id VARCHAR(36) NOT NULL DEFAULT '');
		CREATE INDEX idx_audit_logs_actor ON audit_logs(actor_user_id);`)
	require.NoError(t, err)
	want := []string{"mcp-11111111-1111-4111-8111-111111111111", "embed-11111111-1111-4111-8111-111111111111"}
	for _, actor := range want {
		_, err = db.Exec("INSERT INTO audit_logs(actor_user_id) VALUES(?)", actor)
		require.NoError(t, err, "SQLite already accepts prefixed actors before the marker")
	}
	var before string
	const tableSQL = "SELECT sql FROM sqlite_master WHERE type='table' AND name='audit_logs'"
	require.NoError(t, db.QueryRow(tableSQL).Scan(&before))
	for _, direction := range []string{"up", "down", "up"} {
		_, err = db.Exec(auditActorMigrationSQL(t, "sqlite", direction))
		require.NoError(t, err)
		require.Equal(t, want, auditActorRows(t, db))
		var after string
		require.NoError(t, db.QueryRow(tableSQL).Scan(&after))
		require.Equal(t, before, after, "no SQLite table rebuild is needed")
		require.True(t, sqliteIndexExists(t, db, "idx_audit_logs_actor"))
	}
}
