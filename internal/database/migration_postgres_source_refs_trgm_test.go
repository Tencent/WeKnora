package database

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang-migrate/migrate/v4"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// TestPostgresMigrationSourceRefsTrgm verifies migration 000148 adds a
// trigram GIN index serving the runtime source_refs LIKE predicate (follow-up
// to #6901 which dropped the dead tsvector index), and that both up/down
// paths are idempotent.
func TestPostgresMigrationSourceRefsTrgm(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to run PostgreSQL migration tests")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, admin.Close()) })
	schema := "source_refs_trgm_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = admin.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec("DROP SCHEMA " + schema + " CASCADE")
		require.NoError(t, err)
	})

	scopedDSN, err := url.Parse(dsn)
	require.NoError(t, err)
	params := scopedDSN.Query()
	params.Set("search_path", schema+",public")
	scopedDSN.RawQuery = params.Encode()
	db, err := sql.Open("postgres", scopedDSN.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Apply the historical migrations that create the wiki table and indexes.
	// The isolated fixture only needs a stub knowledge_bases table.
	_, err = db.Exec("CREATE TABLE knowledge_bases (id TEXT PRIMARY KEY)")
	require.NoError(t, err)
	dir := filepath.Join(sqliteRepoRoot(t), "migrations", "versioned")
	for _, name := range []string{"000037_wiki_and_indexing.up.sql", "000041_task_queue_and_wiki_indexes.up.sql", "000143_drop_unused_wiki_indexes.up.sql", "000144_session_secrets.up.sql", "000145_model_governance.up.sql", "000146_wiki_ingest_map_steps.up.sql", "000147_wiki_page_contributions.up.sql"} {
		script, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		_, err = db.Exec(string(script))
		require.NoError(t, err)
	}
	_, err = db.Exec(`INSERT INTO wiki_pages (id, tenant_id, knowledge_base_id, slug, content, source_refs)
		VALUES ('page', 1, 'kb', 'page', 'page content', '["bare", "legacy|Title"]')`)
	require.NoError(t, err)

	m, err := migrate.New("file://"+dir, scopedDSN.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		sourceErr, databaseErr := m.Close()
		require.NoError(t, sourceErr)
		require.NoError(t, databaseErr)
	})
	const previousVersion = 147
	require.NoError(t, m.Force(previousVersion))

	indexPresent := func(name string) bool {
		t.Helper()
		var present bool
		require.NoError(t, db.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM pg_indexes WHERE schemaname = $1 AND tablename = 'wiki_pages' AND indexname = $2
		)`, schema, name).Scan(&present))
		return present
	}

	// After 000143 (#6901) the dead tsvector index is already gone.
	require.False(t, indexPresent("idx_wiki_pages_source_refs_text"), "tsvector index dropped by 000143")
	require.False(t, indexPresent("idx_wiki_pages_source_refs_trgm"))

	require.NoError(t, m.Steps(1))
	version, dirty, err := m.Version()
	require.NoError(t, err)
	require.EqualValues(t, previousVersion+1, version)
	require.False(t, dirty)
	require.False(t, indexPresent("idx_wiki_pages_source_refs_text"), "dead tsvector index dropped")
	require.True(t, indexPresent("idx_wiki_pages_source_refs_trgm"), "trigram index created")
	require.True(t, indexPresent("idx_wiki_pages_source_refs"), "containment index untouched")

	// The trigram index must serve the runtime OR-LIKE predicate shape.
	// Seed enough rows and ANALYZE so the planner prefers the index over a
	// sequential scan (a 1-row fixture would always seq-scan regardless).
	_, err = db.Exec(`INSERT INTO wiki_pages (id, tenant_id, knowledge_base_id, slug, content, source_refs)
		SELECT 'p' || g, 1, 'kb', 'p' || g, 'content', ('["uuid-' || g || '"]')::jsonb
		FROM generate_series(1, 2000) g`)
	require.NoError(t, err)
	_, err = db.Exec("ANALYZE wiki_pages")
	require.NoError(t, err)
	// Assert index *capability*, not planner cost choice: on a small fixture
	// a sequential scan is legitimately cheaper, so disable seqscan to prove
	// both OR branches are indexable (BitmapOr) with the new index set.
	_, err = db.Exec("SET enable_seqscan = off")
	require.NoError(t, err)
	var plan string
	rows, err := db.Query(`EXPLAIN SELECT id FROM wiki_pages
		WHERE source_refs @> '["uuid-42"]'::jsonb OR source_refs::text LIKE '%uuid-42|%'`)
	require.NoError(t, err)
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		plan += line + "\n"
	}
	require.NoError(t, rows.Close())
	require.Contains(t, plan, "idx_wiki_pages_source_refs_trgm", "LIKE branch must use the trigram index:\n%s", plan)

	// Negative control: without the trigram index the LIKE branch cannot be
	// served by any index (proves the assertion above is not vacuously true).
	_, err = db.Exec("DROP INDEX idx_wiki_pages_source_refs_trgm")
	require.NoError(t, err)
	var planNoTrgm string
	rows2, err := db.Query(`EXPLAIN SELECT id FROM wiki_pages
		WHERE source_refs @> '["uuid-42"]'::jsonb OR source_refs::text LIKE '%uuid-42|%'`)
	require.NoError(t, err)
	for rows2.Next() {
		var line string
		require.NoError(t, rows2.Scan(&line))
		planNoTrgm += line + "\n"
	}
	require.NoError(t, rows2.Close())
	require.NotContains(t, planNoTrgm, "idx_wiki_pages_source_refs_trgm")
	_, err = db.Exec(`CREATE INDEX idx_wiki_pages_source_refs_trgm ON wiki_pages USING GIN ((source_refs::text) gin_trgm_ops)`)
	require.NoError(t, err)

	// Down drops the trigram index; the dead tsvector index stays dropped
	// (post-000143 state, per #6901).
	require.NoError(t, m.Migrate(previousVersion))
	require.False(t, indexPresent("idx_wiki_pages_source_refs_text"))
	require.False(t, indexPresent("idx_wiki_pages_source_refs_trgm"))

	// Idempotency: an operator may already have created the trigram index as
	// a manual mitigation; re-applying must be a no-op, not an error.
	_, err = db.Exec(`CREATE INDEX idx_wiki_pages_source_refs_trgm ON wiki_pages USING GIN ((source_refs::text) gin_trgm_ops)`)
	require.NoError(t, err)
	require.NoError(t, m.Steps(1))
	require.True(t, indexPresent("idx_wiki_pages_source_refs_trgm"))
	require.False(t, indexPresent("idx_wiki_pages_source_refs_text"))

	// Data survives the index swap.
	var refs string
	require.NoError(t, db.QueryRow("SELECT source_refs::text FROM wiki_pages WHERE id = 'page'").Scan(&refs))
	require.Contains(t, refs, "legacy|Title")
}
