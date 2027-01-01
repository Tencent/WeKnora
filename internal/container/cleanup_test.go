package container

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/FalkorDB/falkordb-go/v2"
	"github.com/Tencent/WeKnora/internal/stream"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestCleanupRunsRemainingHooksAfterDeadline(t *testing.T) {
	cleaner := NewResourceCleaner()
	var ran []string
	// Registered first, so it runs last unless promoted. This is BrowserSkill's
	// position: an earlier slow hook must not cause it to be skipped.
	cleaner.RegisterWithName("tail", func() error {
		ran = append(ran, "tail")
		return nil
	})
	cleaner.RegisterWithName("slow", func() error {
		time.Sleep(40 * time.Millisecond)
		ran = append(ran, "slow")
		return errors.New("slow failed")
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	errs := cleaner.Cleanup(ctx)
	if len(ran) != 2 || ran[0] != "slow" || ran[1] != "tail" {
		t.Fatalf("ran = %v, want slow then tail", ran)
	}
	if len(errs) != 1 || errs[0].Error() != "slow failed" {
		t.Fatalf("errs = %v, want only the hook error", errs)
	}
}

func TestPromoteRunsNamedHookFirst(t *testing.T) {
	cleaner := NewResourceCleaner()
	var ran []string
	cleaner.RegisterWithName("BrowserSkill", func() error {
		ran = append(ran, "browser")
		return nil
	})
	cleaner.RegisterWithName("later", func() error {
		ran = append(ran, "later")
		return nil
	})
	cleaner.Promote("BrowserSkill")

	if errs := cleaner.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	if len(ran) != 2 || ran[0] != "browser" || ran[1] != "later" {
		t.Fatalf("ran = %v, want browser then later", ran)
	}
}

func TestCleanupAlreadyCanceledContextStillRunsHooks(t *testing.T) {
	cleaner := NewResourceCleaner()
	var n int
	cleaner.Register(func() error {
		n++
		return nil
	})
	cleaner.Register(func() error {
		n++
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if errs := cleaner.Cleanup(ctx); len(errs) != 0 {
		t.Fatalf("errs = %v", errs)
	}
	if n != 2 {
		t.Fatalf("ran %d hooks, want 2", n)
	}
}

func TestInfrastructureCleanupHooksCloseRealResourcesInLIFOOrder(t *testing.T) {
	cleaner := NewResourceCleaner()

	// Nil clients (e.g. Lite mode without Redis/Neo4j/FalkorDB) must be safe no-ops.
	registerDatabaseCleanup(nil, cleaner)
	registerRedisCleanup(nil, cleaner)
	registerDocReaderCleanup(nil, cleaner)
	registerNeo4jCleanup(nil, cleaner)
	registerFalkorDBCleanup(nil, cleaner)
	registerStreamManagerCleanup(nil, cleaner)
	registerDuckDBCleanup(nil, cleaner)
	registerTaskEnqueuerCleanup(nil, cleaner)

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "cleanup.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}

	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})

	// FalkorDB shares the miniredis instance: cleanup only closes the Redis
	// connection, so no FalkorDB command support is required here.
	falkorClient, err := falkordb.FalkorDBNew(&falkordb.ConnectionOption{Addr: mini.Addr()})
	if err != nil {
		t.Fatalf("FalkorDBNew: %v", err)
	}
	registerFalkorDBCleanup(falkorClient, cleaner)
	if err := falkorClient.Conn.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("falkordb ping before cleanup: %v", err)
	}

	streams, err := stream.NewRedisStreamManagerWithClient(rdb, "test", time.Hour)
	if err != nil {
		t.Fatalf("NewRedisStreamManagerWithClient: %v", err)
	}

	// Register core infra first (matching BuildContainer), then a business worker.
	registerDatabaseCleanup(db, cleaner)
	registerRedisCleanup(rdb, cleaner)
	registerStreamManagerCleanup(streams, cleaner)

	var workerSawLiveInfra bool
	cleaner.RegisterWithName("Worker", func() error {
		dbErr := sqlDB.Ping()
		redisErr := rdb.Ping(context.Background()).Err()
		workerSawLiveInfra = dbErr == nil && redisErr == nil
		return nil
	})

	if errs := cleaner.Cleanup(context.Background()); len(errs) != 0 {
		t.Fatalf("Cleanup() errors: %v", errs)
	}
	if !workerSawLiveInfra {
		t.Fatal("worker cleanup ran after DB/Redis were already closed; expected LIFO order")
	}
	if err := sqlDB.Ping(); err == nil {
		t.Fatal("expected SQLite DB to be closed after Cleanup")
	}
	if err := rdb.Ping(context.Background()).Err(); err == nil {
		t.Fatal("expected Redis client to be closed after Cleanup")
	}
	if err := falkorClient.Conn.Ping(context.Background()).Err(); err == nil {
		t.Fatal("expected FalkorDB client to be closed after Cleanup")
	}
}
