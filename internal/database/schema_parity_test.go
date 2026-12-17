package database

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/Tencent/WeKnora/migrations"
	pg_query "github.com/pganalyze/pg_query_go/v6"
	"github.com/stretchr/testify/require"
)

type schemaSnapshot struct {
	Tables map[string]map[string]struct{}
}

func newSchemaSnapshot() *schemaSnapshot {
	return &schemaSnapshot{
		Tables: make(map[string]map[string]struct{}),
	}
}

func (s *schemaSnapshot) clone() *schemaSnapshot {
	cp := newSchemaSnapshot()
	for tbl, cols := range s.Tables {
		colCopy := make(map[string]struct{}, len(cols))
		for c := range cols {
			colCopy[c] = struct{}{}
		}
		cp.Tables[tbl] = colCopy
	}
	return cp
}

// schemaParityExemptions documents the minimal, verified differences between
// the PostgreSQL versioned schema and the SQLite schema. Every entry is
// strictly asserted to still correspond to a real difference so stale
// exemptions cannot accumulate silently.
type schemaParityExemptions struct {
	PostgresOnlyTables  map[string]string
	SQLiteOnlyTables    map[string]string
	PostgresOnlyColumns map[string]map[string]string
	SQLiteOnlyColumns   map[string]map[string]string
}

func defaultSchemaParityExemptions() schemaParityExemptions {
	return schemaParityExemptions{
		PostgresOnlyTables: map[string]string{
			"embeddings": "PostgreSQL pgvector/ParadeDB embeddings table (000002); " +
				"SQLite Lite manages lite_embeddings and vec_embeddings_<dim> in sqliteRetrieverRepo",
			"organization_members_pre_plan3": "Historical PostgreSQL rename backup from " +
				"000045_org_tenant_members; SQLite baseline started with organization_tenant_members",
		},
		SQLiteOnlyTables: map[string]string{},
		PostgresOnlyColumns: map[string]map[string]string{
			"memory_item_embeddings": {
				"embedding": "PostgreSQL pgvector halfvec column (000095); " +
					"SQLite scores raw vectors from memory_item_embeddings.vector in memory",
			},
		},
		SQLiteOnlyColumns: map[string]map[string]string{},
	}
}

func latestEmbeddedMigrationVersion(t *testing.T, fsys fs.FS, dir string) int {
	t.Helper()
	entries, err := fs.ReadDir(fsys, dir)
	require.NoError(t, err)
	latest := -1
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		require.Truef(t, ok, "unexpected migration filename %q", entry.Name())
		ver, convErr := strconv.Atoi(prefix)
		require.NoError(t, convErr)
		if ver > latest {
			latest = ver
		}
	}
	require.GreaterOrEqual(t, latest, 0, "no .up.sql migrations found in %s", dir)
	return latest
}

func parsePostgresVersionedSchema(fsys fs.FS, dir string) (*schemaSnapshot, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	type migrationFile struct {
		version int
		name    string
	}
	var files []migrationFile
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".up.sql") {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			return nil, fmt.Errorf("unexpected migration filename %q", entry.Name())
		}
		ver, convErr := strconv.Atoi(prefix)
		if convErr != nil {
			return nil, fmt.Errorf("parse migration version from %q: %w", entry.Name(), convErr)
		}
		files = append(files, migrationFile{version: ver, name: entry.Name()})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].version != files[j].version {
			return files[i].version < files[j].version
		}
		return files[i].name < files[j].name
	})

	snap := newSchemaSnapshot()
	for _, f := range files {
		raw, readErr := fs.ReadFile(fsys, filepath.ToSlash(filepath.Join(dir, f.name)))
		if readErr != nil {
			return nil, fmt.Errorf("read %s: %w", f.name, readErr)
		}
		if err := applyPostgresSQL(snap, string(raw)); err != nil {
			return nil, fmt.Errorf("apply %s: %w", f.name, err)
		}
	}
	return snap, nil
}

func applyPostgresSQL(snap *schemaSnapshot, sqlText string) error {
	tree, err := pg_query.Parse(sqlText)
	if err != nil {
		return fmt.Errorf("pg_query.Parse: %w", err)
	}
	for _, rawStmt := range tree.Stmts {
		if rawStmt == nil || rawStmt.Stmt == nil {
			continue
		}
		if err := applyPostgresNode(snap, rawStmt.Stmt); err != nil {
			return err
		}
	}
	return nil
}

func applyPostgresNode(snap *schemaSnapshot, node *pg_query.Node) error {
	switch {
	case node.GetCreateStmt() != nil:
		stmt := node.GetCreateStmt()
		tbl := pgRelationName(stmt.Relation)
		if tbl == "" {
			return nil
		}
		if _, exists := snap.Tables[tbl]; exists && stmt.IfNotExists {
			// CREATE TABLE IF NOT EXISTS on an existing table is a no-op in PG.
			return nil
		}
		cols := make(map[string]struct{})
		snap.Tables[tbl] = cols
		for _, elt := range stmt.TableElts {
			if colDef := elt.GetColumnDef(); colDef != nil && colDef.Colname != "" {
				cols[strings.ToLower(colDef.Colname)] = struct{}{}
				continue
			}
			if likeClause := elt.GetTableLikeClause(); likeClause != nil {
				srcTbl := pgRelationName(likeClause.Relation)
				srcCols, ok := snap.Tables[srcTbl]
				if !ok {
					return fmt.Errorf("CREATE TABLE %q LIKE %q references unknown table", tbl, srcTbl)
				}
				for col := range srcCols {
					cols[col] = struct{}{}
				}
			}
		}

	case node.GetCreateTableAsStmt() != nil:
		stmt := node.GetCreateTableAsStmt()
		if stmt.Objtype == pg_query.ObjectType_OBJECT_TABLE && stmt.Into != nil {
			if tbl := pgRelationName(stmt.Into.Rel); tbl != "" {
				return fmt.Errorf(
					"unsupported CREATE TABLE AS %q in PG schema parity extractor; update schema_parity_test.go",
					tbl,
				)
			}
		}

	case node.GetAlterTableStmt() != nil:
		stmt := node.GetAlterTableStmt()
		if stmt.Objtype != pg_query.ObjectType_OBJECT_TABLE {
			return nil
		}
		tbl := pgRelationName(stmt.Relation)
		if tbl == "" {
			return nil
		}
		cols, exists := snap.Tables[tbl]
		if !exists {
			if stmt.MissingOk {
				return nil
			}
			return fmt.Errorf("ALTER TABLE %q references unknown table", tbl)
		}
		for _, cmdNode := range stmt.Cmds {
			cmd := cmdNode.GetAlterTableCmd()
			if cmd == nil {
				continue
			}
			switch cmd.Subtype {
			case pg_query.AlterTableType_AT_AddColumn:
				if cmd.Def != nil {
					if colDef := cmd.Def.GetColumnDef(); colDef != nil && colDef.Colname != "" {
						cols[strings.ToLower(colDef.Colname)] = struct{}{}
					}
				}
			case pg_query.AlterTableType_AT_DropColumn:
				if cmd.Name != "" {
					delete(cols, strings.ToLower(cmd.Name))
				}
			}
		}

	case node.GetRenameStmt() != nil:
		stmt := node.GetRenameStmt()
		tbl := pgRelationName(stmt.Relation)
		if tbl == "" {
			return nil
		}
		switch stmt.RenameType {
		case pg_query.ObjectType_OBJECT_TABLE:
			newName := strings.ToLower(stmt.Newname)
			if cols, ok := snap.Tables[tbl]; ok && newName != "" && newName != tbl {
				snap.Tables[newName] = cols
				delete(snap.Tables, tbl)
			}
		case pg_query.ObjectType_OBJECT_COLUMN:
			oldCol := strings.ToLower(stmt.Subname)
			newCol := strings.ToLower(stmt.Newname)
			if cols, ok := snap.Tables[tbl]; ok && oldCol != "" && newCol != "" {
				if _, exists := cols[oldCol]; exists {
					delete(cols, oldCol)
					cols[newCol] = struct{}{}
				}
			}
		}

	case node.GetDropStmt() != nil:
		stmt := node.GetDropStmt()
		if stmt.RemoveType != pg_query.ObjectType_OBJECT_TABLE {
			return nil
		}
		for _, obj := range stmt.Objects {
			tbl := pgDropTargetName(obj)
			if tbl != "" {
				delete(snap.Tables, tbl)
			}
		}

	case node.GetDoStmt() != nil:
		stmt := node.GetDoStmt()
		for _, arg := range stmt.Args {
			def := arg.GetDefElem()
			if def == nil || def.Defname != "as" || def.Arg == nil {
				continue
			}
			body := def.Arg.GetString_()
			if body == nil || strings.TrimSpace(body.Sval) == "" {
				continue
			}
			if err := applyPostgresDoBody(snap, body.Sval); err != nil {
				return err
			}
		}
	}
	return nil
}

func pgRelationName(rel *pg_query.RangeVar) string {
	if rel == nil || rel.Relname == "" || rel.Relpersistence == "t" {
		return ""
	}
	if rel.Schemaname != "" && !strings.EqualFold(rel.Schemaname, "public") {
		return ""
	}
	return strings.ToLower(rel.Relname)
}

func pgDropTargetName(obj *pg_query.Node) string {
	list := obj.GetList()
	if list == nil || len(list.Items) == 0 {
		return ""
	}
	if len(list.Items) >= 2 {
		if schema := list.Items[0].GetString_(); schema != nil && !strings.EqualFold(schema.Sval, "public") {
			return ""
		}
	}
	last := list.Items[len(list.Items)-1].GetString_()
	if last == nil {
		return ""
	}
	return strings.ToLower(last.Sval)
}

func applyPostgresDoBody(snap *schemaSnapshot, body string) error {
	tag := "$wk_plpgsql$"
	for strings.Contains(body, tag) {
		tag = "$wk_" + strconv.Itoa(len(tag)) + "$"
	}
	wrapped := "CREATE FUNCTION _wk_do_probe() RETURNS void LANGUAGE plpgsql AS " + tag + body + tag + ";"
	rawJSON, err := pg_query.ParsePlPgSqlToJSON(wrapped)
	if err != nil {
		return fmt.Errorf("ParsePlPgSqlToJSON: %w", err)
	}
	var parsed any
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return fmt.Errorf("unmarshal plpgsql AST: %w", err)
	}
	var queries []string
	var dynExecs []string
	collectPlPgSQLExecQueries(parsed, &queries, &dynExecs)
	if len(dynExecs) > 0 {
		return fmt.Errorf(
			"unsupported dynamic PL/pgSQL EXECUTE in migration DO block (%q); update schema_parity_test.go",
			dynExecs[0],
		)
	}
	for _, q := range queries {
		if strings.TrimSpace(q) == "" {
			continue
		}
		if err := applyPostgresSQL(snap, q); err != nil {
			// PL/pgSQL SELECT ... INTO / procedural expressions can reference
			// block variables; only DDL statements matter for schema parity.
			fields := strings.Fields(strings.ToUpper(q))
			if len(fields) > 0 && (fields[0] == "CREATE" || fields[0] == "ALTER" || fields[0] == "DROP") {
				return fmt.Errorf("plpgsql DDL %q: %w", q, err)
			}
		}
	}
	return nil
}

func collectPlPgSQLExecQueries(v any, out *[]string, dynOut *[]string) {
	switch node := v.(type) {
	case map[string]any:
		if execSQL, ok := node["PLpgSQL_stmt_execsql"].(map[string]any); ok {
			if stmtMap, ok := execSQL["sqlstmt"].(map[string]any); ok {
				if expr, ok := stmtMap["PLpgSQL_expr"].(map[string]any); ok {
					if q, ok := expr["query"].(string); ok {
						*out = append(*out, q)
					}
				}
			}
		}
		if dynExec, ok := node["PLpgSQL_stmt_dynexecute"].(map[string]any); ok {
			q := "<dynamic>"
			if queryMap, ok := dynExec["query"].(map[string]any); ok {
				if expr, ok := queryMap["PLpgSQL_expr"].(map[string]any); ok {
					if s, ok := expr["query"].(string); ok && s != "" {
						q = s
					}
				}
			}
			*dynOut = append(*dynOut, q)
		}
		keys := make([]string, 0, len(node))
		for k := range node {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectPlPgSQLExecQueries(node[k], out, dynOut)
		}
	case []any:
		for _, elem := range node {
			collectPlPgSQLExecQueries(elem, out, dynOut)
		}
	}
}

func readSQLiteSchema(db *sql.DB) (*schemaSnapshot, error) {
	snap := newSchemaSnapshot()
	rows, err := db.Query(
		"SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name",
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, strings.ToLower(name))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for _, tbl := range tables {
		if tbl == "schema_migrations" {
			continue
		}
		colRows, err := db.Query("SELECT name FROM pragma_table_info(?)", tbl)
		if err != nil {
			return nil, fmt.Errorf("pragma_table_info(%s): %w", tbl, err)
		}
		cols := make(map[string]struct{})
		for colRows.Next() {
			var colName string
			if err := colRows.Scan(&colName); err != nil {
				_ = colRows.Close()
				return nil, err
			}
			cols[strings.ToLower(colName)] = struct{}{}
		}
		if err := colRows.Err(); err != nil {
			_ = colRows.Close()
			return nil, err
		}
		_ = colRows.Close()
		snap.Tables[tbl] = cols
	}
	return snap, nil
}

func readLivePostgresSchema(db *sql.DB) (*schemaSnapshot, error) {
	snap := newSchemaSnapshot()
	rows, err := db.Query(`
		SELECT c.relname AS table_name, a.attname AS column_name
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid
		WHERE n.nspname = 'public'
		  AND c.relkind IN ('r', 'p')
		  AND a.attnum > 0
		  AND NOT a.attisdropped
		  AND NOT EXISTS (
		      SELECT 1 FROM pg_depend d
		      WHERE d.classid = 'pg_class'::regclass
		        AND d.objid = c.oid
		        AND d.deptype = 'e'
		  )
		ORDER BY c.relname, a.attnum
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var tbl, col string
		if err := rows.Scan(&tbl, &col); err != nil {
			return nil, err
		}
		tbl = strings.ToLower(tbl)
		if tbl == "schema_migrations" {
			continue
		}
		cols := snap.Tables[tbl]
		if cols == nil {
			cols = make(map[string]struct{})
			snap.Tables[tbl] = cols
		}
		cols[strings.ToLower(col)] = struct{}{}
	}
	return snap, rows.Err()
}

func compareSchemas(pg, sq *schemaSnapshot, exempt schemaParityExemptions) []string {
	var diffs []string

	pgTables := sortedMapKeys(pg.Tables)
	sqTables := sortedMapKeys(sq.Tables)

	for _, tbl := range pgTables {
		if _, ok := sq.Tables[tbl]; !ok {
			if _, allowed := exempt.PostgresOnlyTables[tbl]; !allowed {
				diffs = append(diffs, fmt.Sprintf("missing table in SQLite (exists in PG): %s", tbl))
			}
			continue
		}
		if reason, stale := exempt.PostgresOnlyTables[tbl]; stale {
			diffs = append(diffs, fmt.Sprintf(
				"stale PostgresOnlyTables exemption (now exists in SQLite): %s (%s)", tbl, reason,
			))
		}
	}

	for _, tbl := range sqTables {
		if _, ok := pg.Tables[tbl]; !ok {
			if _, allowed := exempt.SQLiteOnlyTables[tbl]; !allowed {
				diffs = append(diffs, fmt.Sprintf("extra table in SQLite (missing in PG): %s", tbl))
			}
			continue
		}
		if reason, stale := exempt.SQLiteOnlyTables[tbl]; stale {
			diffs = append(diffs, fmt.Sprintf(
				"stale SQLiteOnlyTables exemption (now exists in PG): %s (%s)", tbl, reason,
			))
		}
	}

	for _, tbl := range sortedStringMapKeys(exempt.PostgresOnlyTables) {
		if _, ok := pg.Tables[tbl]; !ok {
			diffs = append(diffs, fmt.Sprintf("stale PostgresOnlyTables exemption (no longer in PG): %s", tbl))
		}
	}
	for _, tbl := range sortedStringMapKeys(exempt.SQLiteOnlyTables) {
		if _, ok := sq.Tables[tbl]; !ok {
			diffs = append(diffs, fmt.Sprintf("stale SQLiteOnlyTables exemption (no longer in SQLite): %s", tbl))
		}
	}

	for _, tbl := range pgTables {
		sqCols, ok := sq.Tables[tbl]
		if !ok {
			continue
		}
		pgCols := pg.Tables[tbl]

		for _, col := range sortedSetKeys(pgCols) {
			if _, exists := sqCols[col]; !exists {
				if _, allowed := exempt.PostgresOnlyColumns[tbl][col]; !allowed {
					diffs = append(diffs, fmt.Sprintf("missing column in SQLite (exists in PG): %s.%s", tbl, col))
				}
				continue
			}
			if reason, stale := exempt.PostgresOnlyColumns[tbl][col]; stale {
				diffs = append(diffs, fmt.Sprintf("stale PostgresOnlyColumns exemption: %s.%s (%s)", tbl, col, reason))
			}
		}

		for _, col := range sortedSetKeys(sqCols) {
			if _, exists := pgCols[col]; !exists {
				if _, allowed := exempt.SQLiteOnlyColumns[tbl][col]; !allowed {
					diffs = append(diffs, fmt.Sprintf("extra column in SQLite (missing in PG): %s.%s", tbl, col))
				}
				continue
			}
			if reason, stale := exempt.SQLiteOnlyColumns[tbl][col]; stale {
				diffs = append(diffs, fmt.Sprintf("stale SQLiteOnlyColumns exemption: %s.%s (%s)", tbl, col, reason))
			}
		}
	}

	for _, tbl := range sortedNestedMapKeys(exempt.PostgresOnlyColumns) {
		for _, col := range sortedStringMapKeys(exempt.PostgresOnlyColumns[tbl]) {
			if _, ok := pg.Tables[tbl][col]; !ok {
				diffs = append(diffs, fmt.Sprintf(
					"stale PostgresOnlyColumns exemption (absent in PG): %s.%s", tbl, col,
				))
			}
		}
	}
	for _, tbl := range sortedNestedMapKeys(exempt.SQLiteOnlyColumns) {
		for _, col := range sortedStringMapKeys(exempt.SQLiteOnlyColumns[tbl]) {
			if _, ok := sq.Tables[tbl][col]; !ok {
				diffs = append(diffs, fmt.Sprintf(
					"stale SQLiteOnlyColumns exemption (absent in SQLite): %s.%s", tbl, col,
				))
			}
		}
	}

	sort.Strings(diffs)
	return diffs
}

func assertSQLiteMatchesPostgresSchema(t *testing.T, sqliteDB *sql.DB) {
	t.Helper()
	pgSchema, err := parsePostgresVersionedSchema(migrations.VersionedFS, "versioned")
	require.NoError(t, err)
	require.NotEmpty(t, pgSchema.Tables)

	sqliteSchema, err := readSQLiteSchema(sqliteDB)
	require.NoError(t, err)
	require.NotEmpty(t, sqliteSchema.Tables)

	diffs := compareSchemas(pgSchema, sqliteSchema, defaultSchemaParityExemptions())
	require.Empty(t, diffs, "PG vs SQLite schema drift detected:\n%s", strings.Join(diffs, "\n"))
}

func TestPostgresAndSQLiteSchemaParity(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "parity.db")
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))
	db := openSQLiteDB(t, dbPath)
	assertSQLiteMatchesPostgresSchema(t, db)
}

// TestSchemaParityDetectsDrift verifies that unexempted schema drift in either
// direction (PG -> SQLite or SQLite -> PG), as well as stale exemptions, is
// caught reliably by the automated comparator and PG migration AST parser.
func TestSchemaParityDetectsDrift(t *testing.T) {
	basePG, err := parsePostgresVersionedSchema(migrations.VersionedFS, "versioned")
	require.NoError(t, err)

	dbPath := filepath.Join(t.TempDir(), "parity-negative.db")
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: dbPath}))
	db := openSQLiteDB(t, dbPath)
	baseSQLite, err := readSQLiteSchema(db)
	require.NoError(t, err)

	t.Run("detects unexempted PG table missing in SQLite", func(t *testing.T) {
		pg := basePG.clone()
		pg.Tables["unmirrored_feature_table"] = map[string]struct{}{"id": {}}
		diffs := compareSchemas(pg, baseSQLite, defaultSchemaParityExemptions())
		require.Contains(t, diffs, "missing table in SQLite (exists in PG): unmirrored_feature_table")
	})

	t.Run("detects unexempted PG column missing in SQLite", func(t *testing.T) {
		pg := basePG.clone()
		pg.Tables["sessions"]["unmirrored_pg_col"] = struct{}{}
		diffs := compareSchemas(pg, baseSQLite, defaultSchemaParityExemptions())
		require.Contains(t, diffs, "missing column in SQLite (exists in PG): sessions.unmirrored_pg_col")
	})

	t.Run("detects extra SQLite table missing in PG", func(t *testing.T) {
		sq := baseSQLite.clone()
		sq.Tables["orphan_sqlite_table"] = map[string]struct{}{"id": {}}
		diffs := compareSchemas(basePG, sq, defaultSchemaParityExemptions())
		require.Contains(t, diffs, "extra table in SQLite (missing in PG): orphan_sqlite_table")
	})

	t.Run("detects extra SQLite column missing in PG", func(t *testing.T) {
		sq := baseSQLite.clone()
		sq.Tables["sessions"]["orphan_sqlite_col"] = struct{}{}
		diffs := compareSchemas(basePG, sq, defaultSchemaParityExemptions())
		require.Contains(t, diffs, "extra column in SQLite (missing in PG): sessions.orphan_sqlite_col")
	})

	t.Run("detects stale exemption once parity is restored", func(t *testing.T) {
		exempt := defaultSchemaParityExemptions()
		exempt.PostgresOnlyColumns["sessions"] = map[string]string{"kind": "no longer PG-only"}
		diffs := compareSchemas(basePG, baseSQLite, exempt)
		require.NotEmpty(t, diffs)
		require.Contains(t, diffs[0], "stale PostgresOnlyColumns exemption: sessions.kind")
	})

	t.Run("end-to-end AST parser detects new PG migration column drift", func(t *testing.T) {
		syntheticFS := fstest.MapFS{
			"versioned/000001_init.up.sql": &fstest.MapFile{
				Data: []byte(`
					CREATE TABLE widgets (id TEXT PRIMARY KEY, name TEXT);
					DO $$ BEGIN
						ALTER TABLE widgets ADD COLUMN IF NOT EXISTS secret_col TEXT;
					END $$;
				`),
			},
			"versioned/000002_evolve.up.sql": &fstest.MapFile{
				Data: []byte(`
					ALTER TABLE widgets DROP COLUMN IF EXISTS secret_col;
					ALTER TABLE widgets ADD COLUMN drift_col INT;
				`),
			},
		}
		pg, parseErr := parsePostgresVersionedSchema(syntheticFS, "versioned")
		require.NoError(t, parseErr)
		sq := &schemaSnapshot{
			Tables: map[string]map[string]struct{}{
				"widgets": {"id": {}, "name": {}, "extra_sqlite_col": {}},
			},
		}
		diffs := compareSchemas(pg, sq, schemaParityExemptions{})
		require.Equal(t, []string{
			"extra column in SQLite (missing in PG): widgets.extra_sqlite_col",
			"missing column in SQLite (exists in PG): widgets.drift_col",
		}, diffs)
	})

	t.Run(
		"AST handles rename, drop, temp table, IF NOT EXISTS, LIKE, and fails closed on CTAS/EXECUTE",
		func(t *testing.T) {
			fsys := fstest.MapFS{
				"versioned/000001_init.up.sql": &fstest.MapFile{
					Data: []byte(`
					CREATE TABLE base_items (id TEXT PRIMARY KEY, old_col TEXT, drop_me TEXT);
					CREATE TEMP TABLE scratch_tmp (id TEXT);
					ALTER TABLE base_items DROP COLUMN drop_me;
					CREATE TABLE IF NOT EXISTS base_items (id TEXT PRIMARY KEY, drop_me TEXT);
					ALTER TABLE base_items RENAME COLUMN old_col TO new_col;
					CREATE TABLE cloned_items (LIKE base_items, extra TEXT);
					ALTER TABLE cloned_items RENAME TO renamed_items;
					CREATE TABLE doomed (id TEXT);
					DROP TABLE doomed;
					ALTER TABLE IF EXISTS doomed ADD COLUMN ghost TEXT;
				`),
				},
			}
			pg, err := parsePostgresVersionedSchema(fsys, "versioned")
			require.NoError(t, err)
			require.Equal(t, map[string]map[string]struct{}{
				"base_items":    {"id": {}, "new_col": {}},
				"renamed_items": {"id": {}, "new_col": {}, "extra": {}},
			}, pg.Tables)

			ctasFS := fstest.MapFS{
				"versioned/000001_ctas.up.sql": &fstest.MapFile{
					Data: []byte(`CREATE TABLE sneaky AS SELECT 1 AS id;`),
				},
			}
			_, err = parsePostgresVersionedSchema(ctasFS, "versioned")
			require.ErrorContains(t, err, "CREATE TABLE AS")

			dynFS := fstest.MapFS{
				"versioned/000001_dyn.up.sql": &fstest.MapFile{
					Data: []byte(`DO $$ BEGIN EXECUTE 'CREATE TABLE dyn_tbl (id TEXT)'; END $$;`),
				},
			}
			_, err = parsePostgresVersionedSchema(dynFS, "versioned")
			require.ErrorContains(t, err, "dynamic PL/pgSQL EXECUTE")

			unknownAlterFS := fstest.MapFS{
				"versioned/000001_bad_alter.up.sql": &fstest.MapFile{
					Data: []byte(`ALTER TABLE never_created ADD COLUMN x TEXT;`),
				},
			}
			_, err = parsePostgresVersionedSchema(unknownAlterFS, "versioned")
			require.ErrorContains(t, err, "unknown table")
		})
}

// TestPostgresSchemaASTMatchesLivePostgres cross-checks the static pg_query
// AST extractor against a real PostgreSQL database whenever
// WEKNORA_MIGRATION_TEST_POSTGRES_DSN is configured, ensuring the AST parser
// itself never silently diverges from live PostgreSQL execution.
func TestPostgresSchemaASTMatchesLivePostgres(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set WEKNORA_MIGRATION_TEST_POSTGRES_DSN to cross-check PG AST against live PostgreSQL")
	}

	require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))

	pgDB, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = pgDB.Close() })

	astSchema, err := parsePostgresVersionedSchema(migrations.VersionedFS, "versioned")
	require.NoError(t, err)

	liveSchema, err := readLivePostgresSchema(pgDB)
	require.NoError(t, err)

	var hasVector bool
	require.NoError(t, pgDB.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM pg_extension WHERE extname = 'vector')",
	).Scan(&hasVector))
	if strings.Contains(dsn, "skip_embedding=true") {
		delete(astSchema.Tables, "embeddings")
	}
	if !hasVector {
		delete(astSchema.Tables["memory_item_embeddings"], "embedding")
	}

	diffs := compareSchemas(astSchema, liveSchema, schemaParityExemptions{})
	require.Empty(t, diffs, "PG AST parser diverged from live PostgreSQL schema:\n%s", strings.Join(diffs, "\n"))
}

func sortedMapKeys(m map[string]map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedSetKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedStringMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedNestedMapKeys(m map[string]map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestRetrieverMigrationsEmbeddingsParity pins the retrieval-only schema to
// the primary schema. The retriever migration set consolidates 000002/000007/
// 000112, so adding a column on one side without the other would make
// workspace-store-hosted engines fail at runtime.
func TestRetrieverMigrationsEmbeddingsParity(t *testing.T) {
	pgSchema, err := parsePostgresVersionedSchema(migrations.VersionedFS, "versioned")
	require.NoError(t, err)
	retrieverSchema, err := parsePostgresVersionedSchema(migrations.RetrieverFS, "retriever")
	require.NoError(t, err)

	primary, ok := pgSchema.Tables["embeddings"]
	require.True(t, ok, "primary schema must define embeddings")
	retriever, ok := retrieverSchema.Tables["embeddings"]
	require.True(t, ok, "retriever schema must define embeddings")
	primaryCols := slices.Sorted(maps.Keys(primary))
	retrieverCols := slices.Sorted(maps.Keys(retriever))
	require.Equal(t, primaryCols, retrieverCols)
}
