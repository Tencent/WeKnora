package workspacedb

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// maxOpenConnsPerStore bounds how many connections one dedicated store may
// hold. A publication transaction holds one of these until the main-DB
// transaction commits, so keeping the pool small makes contention explicit
// instead of letting one workspace exhaust the app's connection budget. The
// same pool also serves the retrieval engine hosted in the store (reads and
// writes of the embeddings table), hence the headroom over chunk writes alone.
const maxOpenConnsPerStore = 20

// buildDSN mirrors database.BuildPostgresGORMDSN. It is duplicated here to
// keep this package free of a dependency on internal/database: that package's
// own tests import the repository package, which imports this one.
func buildDSN(host, port, user, password, dbName, sslMode string) string {
	var parts []string
	appendKV := func(k, v string) {
		if v == "" {
			return
		}
		if strings.ContainsAny(v, " \t\r\n'\\") {
			v = "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
		}
		parts = append(parts, k+"="+v)
	}
	appendKV("host", host)
	appendKV("port", port)
	appendKV("user", user)
	appendKV("password", password)
	appendKV("dbname", dbName)
	appendKV("sslmode", sslMode)
	parts = append(parts, "TimeZone=UTC")
	return strings.Join(parts, " ")
}

// parseConfig builds the pgx config whose final TCP sink goes through the same
// SSRF-validated dialer used by the other outbound database clients.
func parseConfig(cfg types.ConnectionConfig) (*pgx.ConnConfig, error) {
	host, port := splitAddr(cfg.Addr)
	sslMode := cfg.SSLMode
	if sslMode == "" {
		sslMode = "disable"
	}
	dsn := buildDSN(host, port, cfg.Username, cfg.Password, cfg.Database, sslMode)
	pgCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse workspace store DSN: %w", err)
	}
	pgCfg.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return utils.SSRFSafeDialContext(ctx, network, addr)
	}
	return pgCfg, nil
}

func splitAddr(addr string) (host, port string) {
	if h, p, err := net.SplitHostPort(addr); err == nil {
		return h, p
	}
	return addr, ""
}

func openStore(cfg types.ConnectionConfig) (*gorm.DB, error) {
	pgCfg, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	sqlDB, err := sql.Open("pgx", stdlib.RegisterConnConfig(pgCfg))
	if err != nil {
		return nil, fmt.Errorf("open workspace store pool: %w", err)
	}
	sqlDB.SetMaxOpenConns(maxOpenConnsPerStore)
	sqlDB.SetMaxIdleConns(2)
	sqlDB.SetConnMaxLifetime(30 * time.Minute)
	return gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{
		NowFunc: func() time.Time { return time.Now().UTC() },
	})
}

// OpenConnection opens a connection pool over a workspace store. The caller
// MUST close the returned *sql.DB once it stops using the pool.
func OpenConnection(cfg types.ConnectionConfig) (*gorm.DB, *sql.DB, error) {
	db, err := openStore(cfg)
	if err != nil {
		return nil, nil, err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, fmt.Errorf("inspect workspace store pool: %w", err)
	}
	return db, sqlDB, nil
}

// keywordBackend is the only BM25 backend the PostgreSQL retriever supports.
const keywordBackend = "pg_search"

// capabilitiesSQL is a read-only probe of everything the retrieval index needs.
const capabilitiesSQL = `SELECT
	EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'vector') AS vector_available,
	CASE WHEN EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'pg_search')
		THEN 'pg_search' ELSE '' END AS keyword_backend`

// Capabilities describes what a workspace store can host. Retrieval
// capability decides whether the retriever migrations can run on it.
type Capabilities struct {
	Vector  bool
	Keyword string
}

// RetrievalReady reports whether this store can host the embeddings table and
// a BM25 keyword index.
func (c *Capabilities) RetrievalReady() bool {
	return c != nil && c.Vector && c.Keyword == keywordBackend
}

// Missing returns human-readable names of the capabilities absent from this
// store, for error messages.
func (c *Capabilities) Missing() []string {
	if c == nil {
		return []string{"vector", keywordBackend}
	}
	var missing []string
	if !c.Vector {
		missing = append(missing, "vector")
	}
	if c.Keyword != keywordBackend {
		missing = append(missing, keywordBackend)
	}
	return missing
}

// TestConnection verifies a workspace store config before it is bound and
// returns its retrieval capabilities. It uses a single short-lived pgx
// connection, so probing an address does not register a global stdlib config
// or leave an idle pool behind. The probe also checks pg_trgm and uuid-ossp,
// which the business migrations need even without the retrieval schema.
func TestConnection(ctx context.Context, cfg types.ConnectionConfig) (*Capabilities, error) {
	pgCfg, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	conn, err := pgx.ConnectConfig(ctx, pgCfg)
	if err != nil {
		return nil, fmt.Errorf("connect workspace store: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var caps Capabilities
	if err := conn.QueryRow(ctx, capabilitiesSQL).Scan(&caps.Vector, &caps.Keyword); err != nil {
		return nil, fmt.Errorf("inspect workspace store capabilities: %w", err)
	}
	// The business migrations create uuid-ossp and pg_trgm unconditionally.
	var missing []string
	rows, err := conn.Query(ctx,
		"SELECT name FROM (VALUES ('uuid-ossp'), ('pg_trgm')) AS required(name) "+
			"WHERE NOT EXISTS (SELECT 1 FROM pg_available_extensions e WHERE e.name = required.name)")
	if err != nil {
		return nil, fmt.Errorf("inspect workspace store extensions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("read workspace store extension: %w", err)
		}
		missing = append(missing, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read workspace store extensions: %w", err)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("workspace store is missing extensions: %s", strings.Join(missing, ", "))
	}
	return &caps, nil
}
