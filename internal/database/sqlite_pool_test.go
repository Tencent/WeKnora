package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestOpenSQLiteConcurrentReadsUnblockedDuringWriteTx(t *testing.T) {
	// Include spaces in the path to exercise macOS "Application Support"-style URIs.
	dbDir := filepath.Join(t.TempDir(), "App Support", "WeKnora Data")
	dbPath := filepath.Join(dbDir, "wal concurrent.db")
	require.NoError(t, createParentDir(dbPath))

	db, err := OpenSQLite(dbPath, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseDB(db) })

	pool, ok := db.ConnPool.(*SQLiteRWPool)
	require.True(t, ok, "file-backed SQLite must use *SQLiteRWPool")
	require.NotNil(t, pool.WriteDB())
	require.NotNil(t, pool.ReadDB())
	require.Equal(t, 1, pool.WriteDB().Stats().MaxOpenConnections)
	require.GreaterOrEqual(t, pool.ReadDB().Stats().MaxOpenConnections, sqliteMinReadConns)

	// Verify WAL mode and foreign keys on both write and read pools.
	var journalMode string
	require.NoError(t, pool.WriteDB().QueryRow("PRAGMA journal_mode").Scan(&journalMode))
	require.Equal(t, "wal", journalMode)

	var writeFK, readFK, readQueryOnly int
	require.NoError(t, pool.WriteDB().QueryRow("PRAGMA foreign_keys").Scan(&writeFK))
	require.NoError(t, pool.ReadDB().QueryRow("PRAGMA foreign_keys").Scan(&readFK))
	require.NoError(t, pool.ReadDB().QueryRow("PRAGMA query_only").Scan(&readQueryOnly))
	require.Equal(t, 1, writeFK)
	require.Equal(t, 1, readFK)
	require.Equal(t, 1, readQueryOnly)

	// Seed a real table and verify sqlite-vec works on both pools.
	require.NoError(t, db.Exec("CREATE TABLE items (id INTEGER PRIMARY KEY, label TEXT NOT NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO items (id, label) VALUES (1, 'committed')").Error)
	require.NoError(t, db.Exec(
		"CREATE VIRTUAL TABLE vec_test USING vec0(embedding float[2] distance_metric=cosine)",
	).Error)
	vecBlob, err := sqlite_vec.SerializeFloat32([]float32{1, 0})
	require.NoError(t, err)
	require.NoError(t, db.Exec("INSERT INTO vec_test(rowid, embedding) VALUES (1, ?)", vecBlob).Error)

	// Hold an explicit write transaction open on the single writer connection.
	txStarted := make(chan struct{})
	releaseTx := make(chan struct{})
	txDone := make(chan error, 1)

	go func() {
		txDone <- db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("INSERT INTO items (id, label) VALUES (2, 'in-flight')").Error; err != nil {
				return err
			}
			// Read-your-own-writes inside the transaction must see row 2 on the write conn.
			var txCount int
			if err := tx.Raw("SELECT COUNT(*) FROM items").Scan(&txCount).Error; err != nil {
				return err
			}
			if txCount != 2 {
				return fmt.Errorf("expected 2 rows inside write tx, got %d", txCount)
			}
			close(txStarted)
			<-releaseTx
			return nil
		})
	}()

	<-txStarted

	// Launch concurrent foreground readers (SELECT, WITH...SELECT, vec0, and ReadOnly tx).
	// Every reader MUST complete before releaseTx is closed — proving reads are NOT blocked
	// behind the active single-connection write transaction.
	const readers = 8
	readErrCh := make(chan error, readers)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			var count int
			if err := db.WithContext(ctx).Raw("SELECT COUNT(*) FROM items").Scan(&count).Error; err != nil {
				readErrCh <- fmt.Errorf("reader %d SELECT: %w", idx, err)
				return
			}
			if count != 1 {
				readErrCh <- fmt.Errorf("reader %d expected 1 committed row during open tx, got %d", idx, count)
				return
			}

			var cteCount int
			if err := db.WithContext(ctx).
				Raw("WITH live AS (SELECT id FROM items) SELECT COUNT(*) FROM live").
				Scan(&cteCount).Error; err != nil {
				readErrCh <- fmt.Errorf("reader %d WITH SELECT: %w", idx, err)
				return
			}
			if cteCount != 1 {
				readErrCh <- fmt.Errorf("reader %d expected 1 CTE row, got %d", idx, cteCount)
				return
			}

			var vecRowID int
			if err := db.WithContext(ctx).
				Raw("SELECT rowid FROM vec_test WHERE embedding MATCH ? AND k = 1", vecBlob).
				Scan(&vecRowID).Error; err != nil {
				readErrCh <- fmt.Errorf("reader %d vec0 SELECT: %w", idx, err)
				return
			}
			if vecRowID != 1 {
				readErrCh <- fmt.Errorf("reader %d expected vec0 rowid 1, got %d", idx, vecRowID)
				return
			}

			// Explicit read-only transaction (matching DocumentProgressService.List).
			err := db.WithContext(ctx).Transaction(func(rtx *gorm.DB) error {
				var snapCount int
				if err := rtx.Raw("SELECT COUNT(*) FROM items").Scan(&snapCount).Error; err != nil {
					return err
				}
				if snapCount != 1 {
					return fmt.Errorf("ro tx saw %d rows, want 1", snapCount)
				}
				return nil
			}, &sql.TxOptions{ReadOnly: true})
			if err != nil {
				readErrCh <- fmt.Errorf("reader %d ReadOnly tx: %w", idx, err)
			}
		}(i)
	}

	readersDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(readersDone)
	}()

	select {
	case <-readersDone:
	case <-time.After(3 * time.Second):
		close(releaseTx)
		t.Fatal("concurrent readers deadlocked/blocked behind open SQLite write transaction")
	}
	close(readErrCh)
	for err := range readErrCh {
		require.NoError(t, err)
	}

	// Release and commit the write transaction; subsequent reads immediately see row 2.
	close(releaseTx)
	require.NoError(t, <-txDone)

	var finalCount int
	require.NoError(t, db.Raw("SELECT COUNT(*) FROM items").Scan(&finalCount).Error)
	require.Equal(t, 2, finalCount)
}

func TestOpenSQLiteWriteReturningAndConcurrentStress(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "stress.db")
	db, err := OpenSQLite(dbPath, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = CloseDB(db) })

	require.NoError(t, db.Exec("CREATE TABLE counters (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)").Error)
	require.NoError(t, db.Exec("INSERT INTO counters (id, n) VALUES (1, 0)").Error)

	// Raw UPDATE ... RETURNING and WITH ... UPDATE ... RETURNING must route to the write pool.
	var next int
	require.NoError(t, db.Raw("UPDATE counters SET n = n + 1 WHERE id = 1 RETURNING n").Scan(&next).Error)
	require.Equal(t, 1, next)

	var cteNext int
	require.NoError(t, db.Raw(
		"WITH target AS (SELECT id FROM counters WHERE id = 1) "+
			"UPDATE counters SET n = n + 1 WHERE id IN (SELECT id FROM target) RETURNING n",
	).Scan(&cteNext).Error)
	require.Equal(t, 2, cteNext)

	// Sustained concurrent writers + readers under -race must hit zero SQLITE_BUSY errors.
	const (
		writerGoroutines = 4
		writesPerWorker  = 25
		readerGoroutines = 8
	)
	stopReaders := make(chan struct{})
	errCh := make(chan error, writerGoroutines+readerGoroutines)

	var readerWG sync.WaitGroup
	for i := 0; i < readerGoroutines; i++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					var val int
					if err := db.Raw("SELECT n FROM counters WHERE id = 1").Scan(&val).Error; err != nil {
						errCh <- err
						return
					}
				}
			}
		}()
	}

	var writerWG sync.WaitGroup
	for i := 0; i < writerGoroutines; i++ {
		writerWG.Add(1)
		go func() {
			defer writerWG.Done()
			for j := 0; j < writesPerWorker; j++ {
				var updated int
				if err := db.Raw("UPDATE counters SET n = n + 1 WHERE id = 1 RETURNING n").
					Scan(&updated).Error; err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	writerWG.Wait()
	close(stopReaders)
	readerWG.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}

	var total int
	require.NoError(t, db.Raw("SELECT n FROM counters WHERE id = 1").Scan(&total).Error)
	require.Equal(t, 2+writerGoroutines*writesPerWorker, total)
}

func TestOpenSQLiteInMemoryDisablesReadPool(t *testing.T) {
	workDir := t.TempDir()
	chdirAndRestore(t, workDir)

	for _, path := range []string{
		"",
		":memory:",
		"file::memory:?cache=shared",
		"file:memtest?mode=memory&cache=shared",
	} {
		name := path
		if name == "" {
			name = "empty-temp"
		}
		t.Run(name, func(t *testing.T) {
			db, err := OpenSQLite(path, nil)
			require.NoError(t, err)
			t.Cleanup(func() { _ = CloseDB(db) })

			pool, ok := db.ConnPool.(*SQLiteRWPool)
			require.True(t, ok)
			require.NotNil(t, pool.WriteDB())
			require.Nil(t, pool.ReadDB(), "in-memory SQLite must not open a separate read pool")

			var fk int
			require.NoError(t, db.Raw("PRAGMA foreign_keys").Scan(&fk).Error)
			require.Equal(t, 1, fk, "foreign_keys PRAGMA must stay enabled")

			require.NoError(t, db.Exec("CREATE TABLE mem_items (id INTEGER PRIMARY KEY)").Error)
			require.NoError(t, db.Exec("INSERT INTO mem_items (id) VALUES (42)").Error)

			var got int
			require.NoError(t, db.Raw("SELECT id FROM mem_items").Scan(&got).Error)
			require.Equal(t, 42, got)
		})
	}
	entries, err := os.ReadDir(workDir)
	require.NoError(t, err)
	require.Empty(t, entries, "in-memory/anonymous SQLite paths must never create files in CWD")
}

func TestOpenSQLitePrepareStmtAndSessionCompatibility(t *testing.T) {
	t.Run("PrepareStmt config shares single pool and closes cleanly", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "prep.db")
		db, err := OpenSQLite(dbPath, &gorm.Config{PrepareStmt: true})
		require.NoError(t, err)

		require.NoError(t, db.Exec("CREATE TABLE prep_items (id INTEGER PRIMARY KEY, name TEXT)").Error)
		require.NoError(t, db.Exec("INSERT INTO prep_items (id, name) VALUES (1, 'a')").Error)

		var name string
		require.NoError(t, db.Raw("SELECT name FROM prep_items WHERE id = ?", 1).Scan(&name).Error)
		require.Equal(t, "a", name)

		// Reusing the same prepared SELECT inside a write transaction must not
		// fail with "sql: Tx.Stmt: statement from different database used".
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			var inside string
			if err := tx.Raw("SELECT name FROM prep_items WHERE id = ?", 1).Scan(&inside).Error; err != nil {
				return err
			}
			require.Equal(t, "a", inside)
			return tx.Exec("UPDATE prep_items SET name = 'b' WHERE id = 1").Error
		}))

		ps, ok := db.ConnPool.(*gorm.PreparedStmtDB)
		require.True(t, ok)
		pool, ok := ps.ConnPool.(*SQLiteRWPool)
		require.True(t, ok)
		require.Nil(t, pool.ReadDB())

		require.NoError(t, CloseDB(db))
		require.Error(t, pool.WriteDB().Ping())
	})

	t.Run("transient Session(PrepareStmt) inside write tx succeeds on RW pool", func(t *testing.T) {
		dbPath := filepath.Join(t.TempDir(), "session_prep.db")
		db, err := OpenSQLite(dbPath, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = CloseDB(db) })

		require.NoError(t, db.Exec("CREATE TABLE prep_items (id INTEGER PRIMARY KEY, name TEXT)").Error)
		require.NoError(t, db.Exec("INSERT INTO prep_items (id, name) VALUES (1, 'x')").Error)

		psDB := db.Session(&gorm.Session{PrepareStmt: true})
		var got string
		require.NoError(t, psDB.Raw("SELECT name FROM prep_items WHERE id = ?", 1).Scan(&got).Error)
		require.Equal(t, "x", got)

		require.NoError(t, psDB.Transaction(func(tx *gorm.DB) error {
			var inside string
			return tx.Raw("SELECT name FROM prep_items WHERE id = ?", 1).Scan(&inside).Error
		}))
	})
}

func TestCloseDBClosesBothSQLitePools(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "close.db")
	db, err := OpenSQLite(dbPath, nil)
	require.NoError(t, err)

	pool, ok := db.ConnPool.(*SQLiteRWPool)
	require.True(t, ok)
	require.NoError(t, pool.WriteDB().Ping())
	require.NoError(t, pool.ReadDB().Ping())

	require.NoError(t, CloseDB(db))
	require.Error(t, pool.WriteDB().Ping(), "write pool must be closed")
	require.Error(t, pool.ReadDB().Ping(), "read pool must be closed")
}

func TestOpenSQLiteAccessModeHandling(t *testing.T) {
	dir := t.TempDir()

	t.Run("mode=rw does not silently create missing file", func(t *testing.T) {
		missing := filepath.Join(dir, "missing.db")
		uri := "file:" + filepath.ToSlash(missing) + "?mode=rw"

		db, err := OpenSQLite(uri, nil)
		require.Error(t, err)
		require.Nil(t, db)
		require.NoFileExists(t, missing)

		err = RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: uri})
		require.Error(t, err)
		require.NoFileExists(t, missing)
	})

	t.Run("mode=ro and immutable=1 are rejected without mutating DB", func(t *testing.T) {
		existing := filepath.Join(dir, "existing.db")
		seedDB, err := OpenSQLite(existing, nil)
		require.NoError(t, err)
		require.NoError(t, seedDB.Exec("CREATE TABLE keep (id INTEGER PRIMARY KEY)").Error)
		require.NoError(t, CloseDB(seedDB))

		for _, suffix := range []string{"?mode=ro", "?mode=rw&mode=ro", "?immutable=1", "?mode=ro&_auth_pass=a;b"} {
			uri := "file:" + filepath.ToSlash(existing) + suffix
			db, err := OpenSQLite(uri, nil)
			require.Error(t, err, "OpenSQLite must reject %s", suffix)
			require.Nil(t, db)

			err = RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{SQLiteDBPath: uri})
			require.Error(t, err, "RunMigrationsWithOptions must reject %s", suffix)
		}

		// Read-only or malformed in-memory URIs must not be rewritten into writable memory DBs.
		roMem := "file::memory:?mode=ro"
		require.Equal(t, roMem, ResolveSQLiteStartupPath(roMem))
		require.Equal(t, "", DialectName(&gorm.DB{}))

		// Verify schema_migrations was never created by the rejected migration attempts.
		verifyDB, err := sql.Open("sqlite3", BuildSQLiteReadDSN(existing))
		require.NoError(t, err)
		defer func() { _ = verifyDB.Close() }()
		var count int
		require.NoError(t, verifyDB.QueryRow(
			"SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'",
		).Scan(&count))
		require.Zero(t, count)
	})

	t.Run("sqlite3:// DSN with query params migrates target file and enforces mode=ro", func(t *testing.T) {
		target := filepath.Join(dir, "dsn_target.db")
		dsn := "sqlite3://" + filepath.ToSlash(target) + "?_busy_timeout=5000"
		require.NoError(t, RunMigrationsWithOptions(dsn, MigrationOptions{}))

		require.FileExists(t, target)
		require.NoFileExists(t, target+"?_busy_timeout=5000")

		ver, dirty, err := GetMigrationVersionWithOptions(dsn, MigrationOptions{})
		require.NoError(t, err)
		require.False(t, dirty)
		require.Greater(t, ver, uint(0))

		roDSN := "sqlite3://" + filepath.ToSlash(target) + "?mode=ro"
		require.Error(t, RunMigrationsWithOptions(roDSN, MigrationOptions{}))
	})
}

func TestIsReadOnlySQL(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT 1", true},
		{"  -- comment\n/* block */ select * from users;", true},
		{"WITH cte AS (SELECT 1) SELECT * FROM cte", true},
		{"WITH RECURSIVE t(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM t WHERE x < 3) SELECT * FROM t", true},
		{"WITH cte AS (SELECT 'SELECT' AS s) UPDATE t SET a = 1 RETURNING id", false},
		{`WITH "select" AS (SELECT 1) DELETE FROM t RETURNING id`, false},
		{"UPDATE task_pending_ops SET fail_count = fail_count + 1 WHERE id = ? RETURNING fail_count", false},
		{"INSERT INTO items (id) VALUES (1) RETURNING id", false},
		{"PRAGMA table_info(users)", false},
		{"SELECT 1; DELETE FROM items", false},
		{"SELECT 'unterminated", false},
	}
	for _, tc := range cases {
		require.Equalf(t, tc.want, isReadOnlySQL(tc.sql), "sql=%q", tc.sql)
	}
}

func createParentDir(dbPath string) error {
	fsPath := SQLiteFilePathForMkdir(dbPath)
	if fsPath == "" {
		return nil
	}
	return mkdirAll(filepath.Dir(fsPath))
}
