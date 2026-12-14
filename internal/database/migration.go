package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/migrations"
	"github.com/golang-migrate/migrate/v4"
	migratedb "github.com/golang-migrate/migrate/v4/database"
	postgresmigrate "github.com/golang-migrate/migrate/v4/database/postgres"
	sqlite3migrate "github.com/golang-migrate/migrate/v4/database/sqlite3"
	_ "github.com/golang-migrate/migrate/v4/source/file"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

var (
	migrationStateMu        sync.RWMutex
	currentMigrationVersion uint
	currentMigrationDirty   bool
	migrationVersionSet     bool
	currentMigrationError   string
)

// CachedMigrationVersion returns the migration version captured at startup.
// Returns (version, dirty, ok). ok is false if the version was never captured.
//
// Note: when migrations fail mid-way, the cache may still be populated via a
// best-effort m.Version() call inside RunMigrationsWithOptions so the system
// info endpoint can surface the partial state. Check CachedMigrationError() to
// distinguish a clean version reading from a recorded-after-failure one.
func CachedMigrationVersion() (uint, bool, bool) {
	migrationStateMu.RLock()
	defer migrationStateMu.RUnlock()
	return currentMigrationVersion, currentMigrationDirty, migrationVersionSet
}

// CachedMigrationError returns the error message captured when the most recent
// migration attempt failed at startup. Empty string means migrations either
// succeeded or were never run.
func CachedMigrationError() string {
	migrationStateMu.RLock()
	defer migrationStateMu.RUnlock()
	return currentMigrationError
}

// setMigrationState records the latest known migration state. Unlike the old
// sync.Once-based setter, this is intentionally idempotent-overwrite so the
// failure path (which runs after Up() errored) can replace the pre-migration
// snapshot taken from the initial m.Version() call.
func setMigrationState(version uint, dirty bool, errMsg string, versionKnown bool) {
	migrationStateMu.Lock()
	defer migrationStateMu.Unlock()
	if versionKnown {
		currentMigrationVersion = version
		currentMigrationDirty = dirty
		migrationVersionSet = true
	}
	currentMigrationError = errMsg
}

// captureMigrationFailure best-effort queries m for the current version so the
// system info endpoint can show "N (failed)" instead of vanishing the row, and
// stores the human-readable error message. Always returns the original error.
func captureMigrationFailure(m *migrate.Migrate, err error) error {
	versionKnown := false
	var ver uint
	var dirty bool
	if m != nil {
		v, d, vErr := m.Version()
		if vErr == nil {
			versionKnown = true
			ver, dirty = v, d
		}
	}
	setMigrationState(ver, dirty, err.Error(), versionKnown)
	return err
}

// RunMigrations executes all pending database migrations
// This should be called during application startup
func RunMigrations(dsn string) error {
	return RunMigrationsWithOptions(dsn, MigrationOptions{AutoRecoverDirty: false})
}

// MigrationOptions configures migration behavior
type MigrationOptions struct {
	// AutoRecoverDirty when true, automatically attempts to recover from dirty state
	// by forcing to the previous version and retrying the migration
	AutoRecoverDirty bool

	// SQLiteDBPath is the raw filesystem path to the SQLite database file.
	// When set, the migrator opens the DB directly via sql.Open instead of
	// parsing a URL-based DSN, which avoids breakage when the path contains
	// spaces (e.g. macOS "Application Support").
	SQLiteDBPath string

	// MigrationsDir overrides the embedded migration SQL files with a local
	// filesystem directory (used by tests exercising partial upgrade paths).
	MigrationsDir string
}

// ownedMigrateDriver wraps a golang-migrate database.Driver so Close() releases
// both the checked-out driver connection and the underlying *sql.DB pool.
type ownedMigrateDriver struct {
	migratedb.Driver
	sqlDB *sql.DB
}

func (d *ownedMigrateDriver) Close() error {
	var drvErr, dbErr error
	if d.Driver != nil {
		drvErr = d.Driver.Close()
	}
	if d.sqlDB != nil {
		dbErr = d.sqlDB.Close()
	}
	return errors.Join(drvErr, dbErr)
}

func parsePostgresMigrateConfig(dsn string) (string, *postgresmigrate.Config, error) {
	cfg := &postgresmigrate.Config{
		MultiStatementMaxSize: postgresmigrate.DefaultMultiStatementMaxSize,
	}
	purl, err := url.Parse(dsn)
	if err != nil || (purl.Scheme != "postgres" && purl.Scheme != "postgresql") {
		return dsn, cfg, nil
	}
	// Populate Config identically to golang-migrate/database/postgres.Open so
	// advisory lock IDs (which hash DatabaseName=purl.Path) and x-* query
	// options stay 100% compatible with scripts/migrate.sh and older replicas.
	cfg.DatabaseName = purl.Path
	q := purl.Query()
	cfg.MigrationsTable = q.Get("x-migrations-table")
	if s := q.Get("x-migrations-table-quoted"); len(s) > 0 {
		quoted, err := strconv.ParseBool(s)
		if err != nil {
			return "", nil, fmt.Errorf("unable to parse option x-migrations-table-quoted: %w", err)
		}
		cfg.MigrationsTableQuoted = quoted
	}
	if len(cfg.MigrationsTable) > 0 && cfg.MigrationsTableQuoted &&
		(cfg.MigrationsTable[0] != '"' || cfg.MigrationsTable[len(cfg.MigrationsTable)-1] != '"') {
		return "", nil, fmt.Errorf(
			"x-migrations-table must be quoted when x-migrations-table-quoted is enabled, current value is: %s",
			cfg.MigrationsTable,
		)
	}
	if s := q.Get("x-statement-timeout"); s != "" {
		timeoutMs, err := strconv.Atoi(s)
		if err != nil {
			return "", nil, fmt.Errorf("unable to parse option x-statement-timeout: %w", err)
		}
		cfg.StatementTimeout = time.Duration(timeoutMs) * time.Millisecond
	}
	if s := q.Get("x-multi-statement-max-size"); len(s) > 0 {
		maxSize, err := strconv.Atoi(s)
		if err != nil {
			return "", nil, fmt.Errorf("unable to parse option x-multi-statement-max-size: %w", err)
		}
		if maxSize > 0 {
			cfg.MultiStatementMaxSize = maxSize
		}
	}
	if s := q.Get("x-multi-statement"); len(s) > 0 {
		enabled, err := strconv.ParseBool(s)
		if err != nil {
			return "", nil, fmt.Errorf("unable to parse option x-multi-statement: %w", err)
		}
		cfg.MultiStatementEnabled = enabled
	}
	return migrate.FilterCustomQuery(purl).String(), cfg, nil
}

func openPostgresMigrateDriver(dsn string) (migratedb.Driver, error) {
	connDSN, cfg, err := parsePostgresMigrateConfig(dsn)
	if err != nil {
		return nil, err
	}
	sqlDB, err := sql.Open("postgres", connDSN)
	if err != nil {
		return nil, fmt.Errorf("failed to open postgres db for migration: %w", err)
	}
	ctx := context.Background()
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("failed to acquire postgres connection for migration: %w", err)
	}
	px, err := postgresmigrate.WithConnection(ctx, conn, cfg)
	if err != nil {
		_ = conn.Close()
		_ = sqlDB.Close()
		return nil, fmt.Errorf("failed to create postgres migrate driver: %w", err)
	}
	return &ownedMigrateDriver{Driver: px, sqlDB: sqlDB}, nil
}

func sqlitePathFromMigrateDSN(dsn string) string {
	raw := strings.TrimSpace(strings.TrimPrefix(dsn, "sqlite3://"))
	if raw == "" || raw == ":memory:" || strings.HasPrefix(raw, "file:") {
		return raw
	}
	// A sqlite3:// DSN carries URL query params rather than a literal filename
	// containing '?'. Convert to a file: URI so query options are parsed and
	// validated instead of escaped into the filename.
	return "file:" + raw
}

func openSQLiteMigrateDriver(dbPath string) (migratedb.Driver, *sql.DB, error) {
	if err := validateWritableSQLitePath(dbPath); err != nil {
		return nil, nil, err
	}
	sqlDB, err := sql.Open("sqlite3", BuildSQLiteMigrateDSN(dbPath))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to open sqlite db for migration: %w", err)
	}
	dbDriver, err := sqlite3migrate.WithInstance(sqlDB, &sqlite3migrate.Config{})
	if err != nil {
		_ = sqlDB.Close()
		return nil, nil, fmt.Errorf("failed to create sqlite3 migrate driver: %w", err)
	}
	return dbDriver, sqlDB, nil
}

func openMigrateInstance(dsn string, opts MigrationOptions) (*migrate.Migrate, *sql.DB, error) {
	isSQLite := opts.SQLiteDBPath != "" || strings.HasPrefix(dsn, "sqlite3://")

	var (
		dbDriver    migratedb.Driver
		sqliteSQLDB *sql.DB
		dbName      string
		err         error
	)
	if isSQLite {
		dbPath := opts.SQLiteDBPath
		if dbPath == "" {
			dbPath = sqlitePathFromMigrateDSN(dsn)
		}
		dbName = "sqlite3"
		dbDriver, sqliteSQLDB, err = openSQLiteMigrateDriver(dbPath)
	} else {
		dbName = "postgres"
		dbDriver, err = openPostgresMigrateDriver(dsn)
	}
	if err != nil {
		return nil, nil, err
	}

	if opts.MigrationsDir != "" {
		m, err := migrate.NewWithDatabaseInstance(fileSourceURL(opts.MigrationsDir), dbName, dbDriver)
		if err != nil {
			_ = dbDriver.Close()
			return nil, nil, fmt.Errorf("failed to create migrate instance: %w", err)
		}
		return m, sqliteSQLDB, nil
	}

	fsys := migrations.VersionedFS
	subdir := "versioned"
	if isSQLite {
		fsys = migrations.SQLiteFS
		subdir = "sqlite"
	}
	srcDriver, err := iofs.New(fsys, subdir)
	if err != nil {
		_ = dbDriver.Close()
		return nil, nil, fmt.Errorf("failed to create embedded migration source: %w", err)
	}
	m, err := migrate.NewWithInstance("iofs", srcDriver, dbName, dbDriver)
	if err != nil {
		_ = srcDriver.Close()
		_ = dbDriver.Close()
		return nil, nil, fmt.Errorf("failed to create migrate instance: %w", err)
	}
	return m, sqliteSQLDB, nil
}

// fileSourceURL converts a local migrations directory into the URL the
// golang-migrate file source accepts.
//
// The source driver runs the URL through net/url and then rejoins Host+Path,
// so the platform separator has to be gone before that parse: a raw Windows
// directory such as `E:\repo\migrations` becomes `file://E:\repo\migrations`,
// where everything after the drive letter is read as a port, and loading fails
// with `invalid port ":\repo\migrations" after host`. On POSIX the leading
// slash already supplies the empty host, which is why the same concatenation
// silently works there.
//
// A value that already carries a source scheme is passed through untouched so
// callers can still hand in a URL of their own.
func fileSourceURL(dir string) string {
	if strings.Contains(dir, "://") {
		return dir
	}
	return "file://" + filepath.ToSlash(dir)
}

// RunMigrationsWithOptions executes all pending database migrations with custom options
func RunMigrationsWithOptions(dsn string, opts MigrationOptions) error {
	ctx := context.Background()

	logger.Infof(ctx, "Starting database migration...")

	m, sqliteSQLDB, err := openMigrateInstance(dsn, opts)
	if err != nil {
		logger.Errorf(ctx, "Failed to initialize migration: %v", err)
		setMigrationState(0, false, err.Error(), false)
		return err
	}
	defer m.Close()

	// Check current version and dirty state before migration
	oldVersion, oldDirty, versionErr := m.Version()
	if versionErr != nil && versionErr != migrate.ErrNilVersion {
		logger.Errorf(ctx, "Failed to get migration version: %v", versionErr)
		return captureMigrationFailure(m, fmt.Errorf("failed to get migration version: %w", versionErr))
	}

	if versionErr == migrate.ErrNilVersion {
		logger.Infof(ctx, "Database has no migration history, will start from version 0")
	} else {
		logger.Infof(ctx, "Current migration version: %d, dirty: %v", oldVersion, oldDirty)
	}

	// If database is in dirty state, try to recover or return error
	if oldDirty {
		logger.Warnf(ctx, "Database is in dirty state at version %d", oldVersion)
		if opts.AutoRecoverDirty {
			logger.Infof(ctx, "AutoRecoverDirty is enabled, attempting recovery...")
			if err := recoverFromDirtyState(ctx, m, oldVersion); err != nil {
				return captureMigrationFailure(m, err)
			}
			// Update oldVersion and versionErr after recovery (e.g. Force(-1) resets to ErrNilVersion).
			oldVersion, _, versionErr = m.Version()
		} else {
			// Calculate the version to force to (usually the previous version)
			forceVersion := int(oldVersion) - 1
			if oldVersion == 0 || forceVersion < 0 {
				forceVersion = 0
			}
			return captureMigrationFailure(m, fmt.Errorf(
				"database is in dirty state at version %d. This usually means a migration failed partway through. "+
					"To fix this:\n"+
					"1. Check if the migration partially applied changes and manually fix if needed\n"+
					"2. Use the force command to set the version to the last successful migration (usually %d):\n"+
					"   ./scripts/migrate.sh force %d\n"+
					"   Or if using make: make migrate-force version=%d\n"+
					"3. After fixing, restart the application to retry the migration\n"+
					"Or enable AutoRecoverDirty option to automatically retry",
				oldVersion,
				forceVersion,
				forceVersion,
				forceVersion,
			))
		}
	}

	// Repair missing v0.7.0–v0.7.2 SQLite baseline objects on existing DBs
	// before applying pending embedded migrations.
	if sqliteSQLDB != nil && opts.MigrationsDir == "" && versionErr == nil && oldVersion < 23 {
		skipV9, repairErr := repairLegacySQLiteV07Baseline(ctx, sqliteSQLDB, oldVersion)
		if repairErr != nil {
			return captureMigrationFailure(m, repairErr)
		}
		if skipV9 {
			if oldVersion < 8 {
				if err := m.Migrate(8); err != nil && err != migrate.ErrNoChange {
					return captureMigrationFailure(m, fmt.Errorf("failed to migrate legacy SQLite to v8: %w", err))
				}
			}
			if err := m.Force(9); err != nil {
				return captureMigrationFailure(
					m,
					fmt.Errorf("failed to mark legacy v9 allow_memory migration applied: %w", err),
				)
			}
		}
	}

	// Run all pending migrations
	logger.Infof(ctx, "Running pending migrations...")
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		logger.Errorf(ctx, "Migration failed: %v", err)
		// Check if error is due to dirty state (in case it became dirty during migration)
		currentVersion, currentDirty, versionCheckErr := m.Version()
		if versionCheckErr == nil && currentDirty {
			logger.Warnf(ctx, "Migration caused dirty state at version %d", currentVersion)
			if opts.AutoRecoverDirty {
				logger.Infof(ctx, "Attempting to recover from dirty state...")
				// Try to recover and retry
				if recoverErr := recoverFromDirtyState(ctx, m, currentVersion); recoverErr != nil {
					return captureMigrationFailure(m, recoverErr)
				}
				// Retry migration after recovery
				logger.Infof(ctx, "Retrying migration after recovery...")
				if retryErr := m.Up(); retryErr != nil && retryErr != migrate.ErrNoChange {
					logger.Errorf(ctx, "Migration failed after recovery attempt: %v", retryErr)
					return captureMigrationFailure(m, fmt.Errorf("migration failed after recovery attempt: %w", retryErr))
				}
			} else {
				// Calculate the version to force to (usually the previous version)
				forceVersion := currentVersion - 1
				if currentVersion == 0 {
					forceVersion = 0
				}
				return captureMigrationFailure(m, fmt.Errorf(
					"migration failed and database is now in dirty state at version %d. "+
						"To fix this:\n"+
						"1. Check if the migration partially applied changes and manually fix if needed\n"+
						"2. Use the force command to set the version to the last successful migration (usually %d):\n"+
						"   ./scripts/migrate.sh force %d\n"+
						"   Or if using make: make migrate-force version=%d\n"+
						"3. After fixing, restart the application to retry the migration\n"+
						"Or enable AutoRecoverDirty option to automatically retry",
					currentVersion,
					forceVersion,
					forceVersion,
					forceVersion,
				))
			}
		} else {
			return captureMigrationFailure(m, fmt.Errorf("failed to run migrations: %w", err))
		}
	}

	// Get current version after migration
	version, dirty, err := m.Version()
	if err != nil && err != migrate.ErrNilVersion {
		return captureMigrationFailure(m, fmt.Errorf("failed to get migration version: %w", err))
	}

	setMigrationState(version, dirty, "", true)

	if oldVersion != version {
		logger.Infof(ctx, "Database migrated from version %d to %d", oldVersion, version)
	} else {
		logger.Infof(ctx, "Database is up to date (version: %d)", version)
	}

	if dirty {
		logger.Warnf(ctx, "Database is in dirty state! Manual intervention may be required.")
	}

	return nil
}

// recoverFromDirtyState attempts to recover from a dirty migration state
// by forcing to the previous version and allowing the migration to be retried
func recoverFromDirtyState(ctx context.Context, m *migrate.Migrate, dirtyVersion uint) error {
	// Special case: if dirty at version 0 (init migration), we cannot go back further
	// The only option is to force to version 0 and retry, but this requires the migration to be idempotent
	if dirtyVersion == 0 {
		logger.Warnf(ctx, "Database is in dirty state at version 0 (init migration). "+
			"This is the initial migration, cannot rollback further. "+
			"Will attempt to clear dirty flag and retry. "+
			"Note: This only works if the init migration uses IF NOT EXISTS clauses.")

		// Force to version -1 (no version) to allow re-running version 0
		// This effectively tells migrate that no migrations have been applied
		if err := m.Force(-1); err != nil {
			return fmt.Errorf(
				"failed to recover from dirty state at version 0. "+
					"Manual intervention required:\n"+
					"1. Check what was partially created in the database\n"+
					"2. Either drop all created objects and retry, or\n"+
					"3. Manually complete the migration and run: ./scripts/migrate.sh force 0\n"+
					"Error: %w", err)
		}

		logger.Infof(ctx, "Cleared migration state, will retry from version 0")
		return nil
	}

	forceVersion := int(dirtyVersion) - 1

	logger.Warnf(ctx, "Database is in dirty state at version %d, attempting auto-recovery by forcing to version %d",
		dirtyVersion, forceVersion)

	// Force to previous version to clear dirty state
	if err := m.Force(forceVersion); err != nil {
		return fmt.Errorf("failed to force migration version during recovery: %w", err)
	}

	logger.Infof(ctx, "Successfully forced migration to version %d, migration will be retried", forceVersion)
	return nil
}

// GetMigrationVersion returns the current migration version for the configured
// DB_DRIVER ("postgres" or "sqlite").
func GetMigrationVersion() (uint, bool, error) {
	driver := strings.ToLower(strings.TrimSpace(os.Getenv("DB_DRIVER")))
	switch driver {
	case DialectSQLite:
		dbPath := os.Getenv("DB_PATH")
		if dbPath == "" {
			dbPath = "./data/weknora.db"
		}
		return GetMigrationVersionWithOptions("sqlite3://"+dbPath, MigrationOptions{
			SQLiteDBPath: dbPath,
		})
	case "", DialectPostgres:
		sslMode, err := ResolvePostgresSSLMode()
		if err != nil {
			return 0, false, err
		}
		dbURL := BuildPostgresURL(
			os.Getenv("DB_USER"),
			os.Getenv("DB_PASSWORD"),
			os.Getenv("DB_HOST"),
			os.Getenv("DB_PORT"),
			os.Getenv("DB_NAME"),
			sslMode,
			"",
		)
		return GetMigrationVersionWithOptions(dbURL, MigrationOptions{})
	default:
		return 0, false, fmt.Errorf("unsupported database driver: %s", driver)
	}
}

// GetMigrationVersionWithOptions returns the current migration version using
// the provided DSN and migration options.
func GetMigrationVersionWithOptions(dsn string, opts MigrationOptions) (uint, bool, error) {
	m, _, err := openMigrateInstance(dsn, opts)
	if err != nil {
		return 0, false, err
	}
	defer m.Close()

	version, dirty, err := m.Version()
	if err != nil {
		return 0, false, err
	}

	return version, dirty, nil
}
