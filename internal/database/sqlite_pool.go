package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

const (
	sqliteBusyTimeoutMS   = "5000"
	sqliteConnMaxLifetime = 10 * time.Minute
	sqliteMinReadConns    = 4
	sqliteMaxReadConns    = 8
)

var (
	sqliteVecAutoOnce sync.Once
	sqliteMemSeq      atomic.Uint64
)

// ensureSQLiteVecAuto registers sqlite-vec as an SQLite auto-extension once per
// process so every connection opened in both write and read pools loads vec0.
func ensureSQLiteVecAuto() {
	sqliteVecAutoOnce.Do(func() {
		sqlite_vec.Auto()
	})
}

// IsInMemorySQLitePath reports whether dbPath addresses an in-memory or
// anonymous temporary SQLite database that cannot be shared across independent
// read/write connection pools.
func IsInMemorySQLitePath(dbPath string) bool {
	trimmed := strings.TrimSpace(dbPath)
	if trimmed == "" || trimmed == ":memory:" {
		return true
	}
	if !strings.HasPrefix(trimmed, "file:") {
		return false
	}
	rest, _, _ := strings.Cut(trimmed[len("file:"):], "#")
	base, rawQuery, hasQuery := strings.Cut(rest, "?")
	if base == "" || base == ":memory:" {
		return true
	}
	if hasQuery {
		if q, err := url.ParseQuery(rawQuery); err == nil {
			if strings.EqualFold(q.Get("mode"), "memory") {
				return true
			}
		}
	}
	return false
}

// SQLiteFilePathForMkdir extracts the filesystem path for creating parent
// directories, returning "" for in-memory SQLite paths.
func SQLiteFilePathForMkdir(dbPath string) string {
	trimmed := strings.TrimSpace(dbPath)
	if IsInMemorySQLitePath(trimmed) {
		return ""
	}
	if strings.HasPrefix(trimmed, "file:") {
		rest, _, _ := strings.Cut(trimmed[len("file:"):], "#")
		base, _, _ := strings.Cut(rest, "?")
		if unescaped, err := url.PathUnescape(base); err == nil {
			base = unescaped
		}
		return filepath.FromSlash(base)
	}
	return trimmed
}

// ResolveSQLiteStartupPath turns private (non-shared) or anonymous in-memory
// SQLite paths such as ":memory:", "", or "file:?mode=memory&cache=shared"
// into a unique process-scoped named shared-memory URI so OpenSQLite and
// RunMigrationsWithOptions target the exact same database. File-backed paths
// and already-named shared memory URIs are returned unchanged.
func ResolveSQLiteStartupPath(dbPath string) string {
	trimmed := strings.TrimSpace(dbPath)
	if !IsInMemorySQLitePath(trimmed) {
		return dbPath
	}
	// Preserve invalid or read-only URIs so OpenSQLite / migrator reject them
	// explicitly instead of rewriting them into a writable memory database.
	if validateWritableSQLitePath(trimmed) != nil {
		return dbPath
	}
	if strings.HasPrefix(trimmed, "file:") {
		rest, _, _ := strings.Cut(trimmed[len("file:"):], "#")
		base, rawQuery, hasQuery := strings.Cut(rest, "?")
		// Empty basename ("file:?mode=memory&cache=shared") is still an
		// anonymous private DB in SQLite and cannot be shared across pools.
		if base != "" && hasQuery {
			if q, err := url.ParseQuery(rawQuery); err == nil && strings.EqualFold(q.Get("cache"), "shared") {
				return dbPath
			}
		}
	}
	return fmt.Sprintf("file:weknora_mem_%d?mode=memory&cache=shared", sqliteMemSeq.Add(1))
}

// validateWritableSQLitePath validates query syntax on SQLite file URIs and
// rejects URIs that explicitly request read-only or immutable access when
// opening a writable or migratable handle.
func validateWritableSQLitePath(dbPath string) error {
	trimmed := strings.TrimSpace(dbPath)
	if !strings.HasPrefix(trimmed, "file:") {
		return nil
	}
	rest, _, _ := strings.Cut(trimmed[len("file:"):], "#")
	_, rawQuery, hasQuery := strings.Cut(rest, "?")
	if !hasQuery {
		return nil
	}
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return fmt.Errorf("invalid SQLite URI query in %q: %w", dbPath, err)
	}
	for _, mode := range q["mode"] {
		if strings.EqualFold(strings.TrimSpace(mode), "ro") {
			return fmt.Errorf("SQLite URI %q requests mode=ro and cannot be opened for write/migration", dbPath)
		}
	}
	for _, imm := range q["immutable"] {
		switch strings.ToLower(strings.TrimSpace(imm)) {
		case "1", "true", "on", "yes":
			return fmt.Errorf(
				"SQLite URI %q requests immutable access and cannot be opened for write/migration",
				dbPath,
			)
		}
	}
	return nil
}

// BuildSQLiteWriteDSN returns the mattn/go-sqlite3 DSN for the single-writer
// pool. File-backed databases enable WAL mode, foreign keys, busy timeout, and
// BEGIN IMMEDIATE write transactions to avoid lock-upgrade SQLITE_BUSY errors.
// Operator-specified mode (e.g. mode=rw) and immutable params are preserved.
func BuildSQLiteWriteDSN(dbPath string) string {
	params := url.Values{
		"_busy_timeout": {sqliteBusyTimeoutMS},
		"_foreign_keys": {"on"},
	}
	stripKeys := []string{"_query_only", "_fk", "_timeout"}
	if !IsInMemorySQLitePath(dbPath) {
		params.Set("_journal_mode", "WAL")
		params.Set("_txlock", "immediate")
		stripKeys = append(stripKeys, "_journal")
	}
	return buildSQLiteDSN(dbPath, params, stripKeys)
}

// BuildSQLiteReadDSN returns the mattn/go-sqlite3 URI DSN for the concurrent
// read-only pool on a file-backed WAL database.
func BuildSQLiteReadDSN(dbPath string) string {
	params := url.Values{
		"mode":          {"ro"},
		"_query_only":   {"1"},
		"_busy_timeout": {sqliteBusyTimeoutMS},
		"_foreign_keys": {"on"},
	}
	return buildSQLiteDSN(dbPath, params, []string{
		"_journal_mode", "_journal", "_txlock", "_fk", "_timeout", "immutable",
	})
}

// BuildSQLiteMigrateDSN returns a safe SQLite URI DSN for golang-migrate that
// preserves spaces, special path characters, and operator-specified access
// modes while setting busy_timeout.
func BuildSQLiteMigrateDSN(dbPath string) string {
	params := url.Values{
		"_busy_timeout": {sqliteBusyTimeoutMS},
	}
	return buildSQLiteDSN(dbPath, params, []string{"_query_only", "_timeout"})
}

func buildSQLiteDSN(dbPath string, overrides url.Values, stripKeys []string) string {
	trimmed := strings.TrimSpace(dbPath)
	var base string
	merged := url.Values{}

	switch {
	case strings.HasPrefix(trimmed, "file:"):
		withoutFrag, _, _ := strings.Cut(trimmed, "#")
		var rawQuery string
		base, rawQuery, _ = strings.Cut(withoutFrag, "?")
		if existing, err := url.ParseQuery(rawQuery); err == nil {
			merged = existing
		}
	case trimmed == "":
		// SQLite URI "file:" opens an anonymous temporary DB while letting
		// go-sqlite3 parse ?params (a leading '?' at index 0 is ignored).
		base = "file:"
	case trimmed == ":memory:":
		base = trimmed
	default:
		base = "file:" + escapeSQLiteURIPath(filepath.ToSlash(trimmed))
	}

	for _, k := range stripKeys {
		merged.Del(k)
	}
	for k, vals := range overrides {
		merged[k] = append([]string(nil), vals...)
	}
	if len(merged) == 0 {
		return base
	}
	return base + "?" + merged.Encode()
}

// escapeSQLiteURIPath escapes characters with special meaning in SQLite URI
// filenames per https://www.sqlite.org/uri.html while preserving path slashes
// and spaces.
func escapeSQLiteURIPath(p string) string {
	r := strings.NewReplacer("%", "%25", "?", "%3F", "#", "%23")
	return r.Replace(p)
}

func defaultSQLiteReadMaxOpenConns() int {
	n := runtime.NumCPU()
	if n < sqliteMinReadConns {
		return sqliteMinReadConns
	}
	if n > sqliteMaxReadConns {
		return sqliteMaxReadConns
	}
	return n
}

// SQLiteRWPool routes SQLite queries across a single-connection writer pool and
// a multi-connection read-only pool so WAL readers are not serialized behind
// background writes.
//
// Explicit read-write transactions (db.Transaction / db.Begin) always begin on
// the write pool and replace Statement.ConnPool with *sql.Tx, preserving
// read-your-own-writes consistency inside the transaction. Explicit read-only
// transactions (sql.TxOptions{ReadOnly: true}) begin on the read pool when
// available so foreground snapshot reads remain unblocked during writes.
type SQLiteRWPool struct {
	write *sql.DB
	read  *sql.DB
}

var (
	_ gorm.ConnPool       = (*SQLiteRWPool)(nil)
	_ gorm.TxBeginner     = (*SQLiteRWPool)(nil)
	_ gorm.GetDBConnector = (*SQLiteRWPool)(nil)
	_ io.Closer           = (*SQLiteRWPool)(nil)
)

// WriteDB returns the underlying single-writer *sql.DB pool.
func (p *SQLiteRWPool) WriteDB() *sql.DB {
	if p == nil {
		return nil
	}
	return p.write
}

// ReadDB returns the underlying concurrent read-only *sql.DB pool, or nil for
// in-memory databases that share a single connection.
func (p *SQLiteRWPool) ReadDB() *sql.DB {
	if p == nil {
		return nil
	}
	return p.read
}

// GetDBConn implements gorm.GetDBConnector so db.DB() and db.Connection() return
// the writable connection pool.
func (p *SQLiteRWPool) GetDBConn() (*sql.DB, error) {
	if p == nil || p.write == nil {
		return nil, gorm.ErrInvalidDB
	}
	return p.write, nil
}

// BeginTx implements gorm.TxBeginner. Read-write transactions always acquire
// the single write connection; read-only transactions use the concurrent read
// pool when present.
func (p *SQLiteRWPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (*sql.Tx, error) {
	if opts != nil && opts.ReadOnly && p.read != nil {
		return p.read.BeginTx(ctx, opts)
	}
	return p.write.BeginTx(ctx, opts)
}

// PrepareContext implements gorm.ConnPool. Statements are always prepared on
// the write pool so a statement cached by GORM PreparedStmtDB can be bound onto
// a write transaction without crossing *sql.DB instances.
func (p *SQLiteRWPool) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	return p.write.PrepareContext(ctx, query)
}

// ExecContext implements gorm.ConnPool and always routes to the write pool.
func (p *SQLiteRWPool) ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error) {
	return p.write.ExecContext(ctx, query, args...)
}

// QueryContext implements gorm.ConnPool, routing verified read-only queries to
// the read pool and write-returning queries (e.g. UPDATE ... RETURNING) to the
// write pool.
func (p *SQLiteRWPool) QueryContext(ctx context.Context, query string, args ...interface{}) (*sql.Rows, error) {
	return p.poolForQuery(query).QueryContext(ctx, query, args...)
}

// QueryRowContext implements gorm.ConnPool.
func (p *SQLiteRWPool) QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row {
	return p.poolForQuery(query).QueryRowContext(ctx, query, args...)
}

// Close closes both the read and write connection pools.
func (p *SQLiteRWPool) Close() error {
	if p == nil {
		return nil
	}
	var readErr, writeErr error
	if p.read != nil {
		readErr = p.read.Close()
	}
	if p.write != nil {
		writeErr = p.write.Close()
	}
	return errors.Join(readErr, writeErr)
}

func (p *SQLiteRWPool) poolForQuery(query string) *sql.DB {
	if p.read != nil && isReadOnlySQL(query) {
		return p.read
	}
	return p.write
}

// OpenSQLite opens a GORM SQLite database with sqlite-vec enabled and, for
// file-backed databases, configures separate single-writer WAL and concurrent
// read-only connection pools.
func OpenSQLite(dbPath string, gormCfg *gorm.Config) (*gorm.DB, error) {
	if err := validateWritableSQLitePath(dbPath); err != nil {
		return nil, err
	}
	ensureSQLiteVecAuto()

	cfgCopy := gorm.Config{}
	if gormCfg != nil {
		cfgCopy = *gormCfg
	}
	if cfgCopy.NowFunc == nil {
		cfgCopy.NowFunc = func() time.Time {
			return time.Now().UTC()
		}
	}

	isMem := IsInMemorySQLitePath(dbPath)
	writeDB, err := sql.Open(sqlite.DriverName, BuildSQLiteWriteDSN(dbPath))
	if err != nil {
		return nil, fmt.Errorf("failed to open SQLite write pool: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	if isMem {
		// Recycling the lone connection of an in-memory SQLite DB destroys it.
		writeDB.SetConnMaxLifetime(0)
	} else {
		writeDB.SetConnMaxLifetime(sqliteConnMaxLifetime)
	}

	// Ping on the writer first so file-backed DBs are created and switched to
	// WAL mode before any mode=ro reader connects.
	if err := writeDB.Ping(); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("failed to ping SQLite write pool: %w", err)
	}

	// Disable the split read pool for in-memory DBs (cannot share memory across
	// separate *sql.DB pools) and when PrepareStmt is enabled (GORM's
	// PreparedStmtDB binds cached *sql.Stmt onto transactions and requires one
	// underlying *sql.DB).
	var readDB *sql.DB
	if !isMem && !cfgCopy.PrepareStmt {
		readDB, err = sql.Open(sqlite.DriverName, BuildSQLiteReadDSN(dbPath))
		if err != nil {
			_ = writeDB.Close()
			return nil, fmt.Errorf("failed to open SQLite read pool: %w", err)
		}
		readMaxOpen := defaultSQLiteReadMaxOpenConns()
		readDB.SetMaxOpenConns(readMaxOpen)
		readDB.SetMaxIdleConns(readMaxOpen)
		readDB.SetConnMaxLifetime(sqliteConnMaxLifetime)
		if err := readDB.Ping(); err != nil {
			_ = readDB.Close()
			_ = writeDB.Close()
			return nil, fmt.Errorf("failed to ping SQLite read pool: %w", err)
		}
	}

	pool := &SQLiteRWPool{
		write: writeDB,
		read:  readDB,
	}

	db, err := gorm.Open(sqlite.New(sqlite.Config{Conn: pool}), &cfgCopy)
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	return db, nil
}

// CloseDB closes all underlying connection pools attached to a *gorm.DB,
// including cached prepared statements and both write/read SQLite pools.
func CloseDB(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if db.Config != nil && db.ConnPool != nil {
		connPool := db.ConnPool
		if ps, ok := connPool.(*gorm.PreparedStmtDB); ok && ps != nil {
			ps.Close()
			connPool = ps.ConnPool
		}
		if closer, ok := connPool.(io.Closer); ok && !isTypedNil(closer) {
			return closer.Close()
		}
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func isTypedNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	default:
		return false
	}
}

// isReadOnlySQL reports whether query is a single read-only SQLite SELECT
// statement (including WITH ... SELECT/VALUES CTEs). Any DML/DDL, PRAGMA,
// RETURNING write, multi-statement batch, or unparseable construct returns
// false so it safely executes on the write pool.
func isReadOnlySQL(query string) bool {
	s := newSQLScanner(query)
	tok, ok := s.nextToken()
	if !ok || !tok.isWord {
		return false
	}
	switch strings.ToUpper(tok.text) {
	case "SELECT", "VALUES":
		return !s.hasSecondStatement()
	case "WITH":
		if !s.cteLeadsToRead() {
			return false
		}
		return !s.hasSecondStatement()
	default:
		return false
	}
}

type sqlToken struct {
	text   string
	isWord bool
}

type sqlScanner struct {
	src string
	pos int
	bad bool
}

func newSQLScanner(src string) *sqlScanner {
	return &sqlScanner{src: src}
}

func (s *sqlScanner) skipTrivia() {
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' {
			s.pos++
			continue
		}
		if c == '-' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '-' {
			s.pos += 2
			for s.pos < len(s.src) && s.src[s.pos] != '\n' {
				s.pos++
			}
			continue
		}
		if c == '/' && s.pos+1 < len(s.src) && s.src[s.pos+1] == '*' {
			s.pos += 2
			closed := false
			for s.pos+1 < len(s.src) {
				if s.src[s.pos] == '*' && s.src[s.pos+1] == '/' {
					s.pos += 2
					closed = true
					break
				}
				s.pos++
			}
			if !closed {
				s.bad = true
				s.pos = len(s.src)
			}
			continue
		}
		break
	}
}

func (s *sqlScanner) skipQuoted(quote byte) {
	s.pos++ // opening quote
	for s.pos < len(s.src) {
		if s.src[s.pos] == quote {
			s.pos++
			if s.pos < len(s.src) && s.src[s.pos] == quote {
				s.pos++
				continue
			}
			return
		}
		s.pos++
	}
	s.bad = true
}

func (s *sqlScanner) skipBracketed() {
	s.pos++ // '['
	for s.pos < len(s.src) {
		if s.src[s.pos] == ']' {
			s.pos++
			return
		}
		s.pos++
	}
	s.bad = true
}

func (s *sqlScanner) nextToken() (sqlToken, bool) {
	s.skipTrivia()
	if s.bad || s.pos >= len(s.src) {
		return sqlToken{}, false
	}
	c := s.src[s.pos]
	switch c {
	case '\'', '"', '`':
		s.skipQuoted(c)
		if s.bad {
			return sqlToken{}, false
		}
		return sqlToken{text: string(c)}, true
	case '[':
		s.skipBracketed()
		if s.bad {
			return sqlToken{}, false
		}
		return sqlToken{text: "["}, true
	}
	if isSQLWordStart(c) {
		start := s.pos
		s.pos++
		for s.pos < len(s.src) && isSQLWordPart(s.src[s.pos]) {
			s.pos++
		}
		return sqlToken{text: s.src[start:s.pos], isWord: true}, true
	}
	s.pos++
	return sqlToken{text: string(c)}, true
}

func (s *sqlScanner) cteLeadsToRead() bool {
	depth := 0
	for {
		tok, ok := s.nextToken()
		if !ok {
			return false
		}
		switch tok.text {
		case "(":
			depth++
			continue
		case ")":
			depth--
			if depth < 0 {
				return false
			}
			continue
		case ";":
			return false
		}
		if depth != 0 || !tok.isWord {
			continue
		}
		switch strings.ToUpper(tok.text) {
		case "SELECT", "VALUES":
			return true
		case "INSERT", "UPDATE", "DELETE", "REPLACE":
			return false
		}
	}
}

func (s *sqlScanner) hasSecondStatement() bool {
	for {
		tok, ok := s.nextToken()
		if !ok {
			return s.bad
		}
		if tok.text == ";" {
			_, hasMore := s.nextToken()
			return hasMore || s.bad
		}
	}
}

func isSQLWordStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isSQLWordPart(c byte) bool {
	return isSQLWordStart(c) || (c >= '0' && c <= '9')
}
