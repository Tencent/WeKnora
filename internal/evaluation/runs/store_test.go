package runs

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func fixture(t *testing.T, pg bool) (*Store, *gorm.DB) {
	t.Helper()
	var dialector gorm.Dialector
	dialect := "sqlite"
	if pg {
		dsn := os.Getenv("EVALUATION_RUNS_POSTGRES_DSN")
		if dsn == "" {
			if os.Getenv("REQUIRE_EVALUATION_RUNS_POSTGRES") == "1" {
				t.Fatal("required PostgreSQL DSN missing")
			}
			t.Skip("isolated PostgreSQL DSN not configured")
		}
		// Dedicated disposable database only; never operate on an application DB.
		if !strings.Contains(dsn, "/weknora_evaluation_runs_test?") {
			t.Fatal("dedicated test database required")
		}
		admin, err := gorm.Open(
			postgres.Open(dsn),
			&gorm.Config{Logger: logger.Default.LogMode(logger.Silent)},
		)
		require.NoError(t, err)
		adminPool, err := admin.DB()
		require.NoError(t, err)
		schema := "runs_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(
			func() { require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error); _ = adminPool.Close() },
		)
		parsed, err := url.Parse(dsn)
		require.NoError(t, err)
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		dialector, dialect = postgres.Open(parsed.String()), "versioned"
	} else {
		dialector = sqlite.Open(filepath.Join(t.TempDir(), "runs.db") + "?_foreign_keys=on&_busy_timeout=10000")
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if pg {
		conn.SetMaxOpenConns(8)
		conn.SetMaxIdleConns(8)
	}
	raw, err := os.ReadFile(
		filepath.Join("..", "..", "..", "migrations", dialect, "003057_evaluation_runs.up.sql"),
	)
	require.NoError(t, err)
	for range 2 {
		require.NoError(t, db.Exec(string(raw)).Error)
	}
	return New(db), db
}

func TestEvaluationRunsReceiptsAndRestart(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s, db := fixture(t, pg)
			ctx := context.Background()
			r, err := s.Create(
				ctx,
				1,
				"same-run-key",
				map[string]any{"dataset": "immutable-v1"},
				1,
				2,
			)
			require.NoError(t, err)
			same, err := s.Create(
				ctx,
				1,
				"same-run-key",
				map[string]any{"dataset": "immutable-v1"},
				1,
				2,
			)
			require.NoError(t, err)
			require.Equal(t, r.ID, same.ID)
			_, err = s.Create(ctx, 1, "same-run-key", map[string]any{"dataset": "changed"}, 1, 2)
			require.ErrorIs(t, err, ErrConflict)
			_, err = s.Get(ctx, 2, r.ID)
			require.ErrorIs(t, err, gorm.ErrRecordNotFound)
			r, err = s.Claim(ctx, 1, r.ID)
			require.NoError(t, err)
			i, cached, err := s.Begin(ctx, 1, r.ID, r.Owner, -1, "{}")
			require.NoError(t, err)
			require.False(t, cached)
			require.NoError(t, s.Complete(ctx, i, "{}", nil))
			q, _, err := s.Begin(ctx, 1, r.ID, r.Owner, 0, "{}")
			require.NoError(t, err)
			require.NoError(
				t,
				db.Model(&Run{}).
					Where("tenant_id=? AND id=?", 1, r.ID).
					Update("lease_until", time.Now().UTC().Add(-time.Minute)).
					Error,
			)
			restarted := New(db)
			expired, err := restarted.Get(ctx, 1, r.ID)
			require.NoError(t, err)
			require.Equal(t, "needs_review", expired.State)
			require.ErrorIs(t, restarted.Control(ctx, 1, r.ID, "resume"), ErrUnknown)
			require.ErrorIs(
				t,
				restarted.Update(ctx, 1, r.ID, r.Owner, map[string]any{"finished": 1}),
				ErrFence,
			)
			// A late exact receipt may settle the original call without a new charge.
			require.NoError(t, restarted.Complete(ctx, q, `{"answer":"retained"}`, nil))
			require.NoError(t, restarted.Control(ctx, 1, r.ID, "resume"))
			newer, err := restarted.Claim(ctx, 1, r.ID)
			require.NoError(t, err)
			require.NotEqual(t, r.Owner, newer.Owner)
			got, cached, err := restarted.Begin(ctx, 1, r.ID, newer.Owner, 0, "{}")
			require.NoError(t, err)
			require.True(t, cached)
			require.Equal(t, q.InvocationID, got.InvocationID)
			require.NoError(t, restarted.Finish(ctx, 1, r.ID, newer.Owner, true))
			done, err := restarted.Get(ctx, 1, r.ID)
			require.NoError(t, err)
			require.Equal(t, "succeeded", done.State)
			require.Equal(t, 2, done.StepsStarted)
			require.ErrorIs(t, restarted.Control(ctx, 1, r.ID, "resume"), ErrConflict)
			raw, err := os.ReadFile(
				filepath.Join(
					"..",
					"..",
					"..",
					"migrations",
					map[bool]string{true: "versioned", false: "sqlite"}[pg],
					"003057_evaluation_runs.down.sql",
				),
			)
			require.NoError(t, err)
			require.NoError(t, db.Exec(string(raw)).Error)
			items, err := restarted.Items(ctx, 1, r.ID)
			require.NoError(t, err)
			require.Len(t, items, 2)
		})
	}
}

func TestEvaluationRunsGlobalAdmissionAndControls(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s, db := fixture(t, pg)
			ctx := context.Background()
			var admitted atomic.Int32
			var wg sync.WaitGroup
			var ids []string
			for i := range 8 {
				r, err := s.Create(ctx, uint64(i+1), uuid.NewString(), map[string]int{"i": i}, 1, 2)
				require.NoError(t, err)
				ids = append(ids, r.ID)
			}
			for i, id := range ids {
				wg.Add(1)
				go func(i int, id string) {
					defer wg.Done()
					_, err := New(db).Claim(ctx, uint64(i+1), id)
					if err == nil {
						admitted.Add(1)
					} else if !errors.Is(err, ErrBusy) {
						t.Errorf("claim: %v", err)
					}
				}(i, id)
			}
			wg.Wait()
			require.EqualValues(t, 2, admitted.Load())
			var live []Run
			require.NoError(t, db.Where("state='running'").Find(&live).Error)
			require.Len(t, live, 2)
			r := live[0]
			require.NoError(t, s.Control(ctx, r.TenantID, r.ID, "pause"))
			_, _, err := s.Begin(ctx, r.TenantID, r.ID, r.Owner, 0, "{}")
			require.ErrorIs(t, err, ErrPaused)
			control, err := s.Heartbeat(ctx, r.TenantID, r.ID, r.Owner)
			require.NoError(t, err)
			require.Equal(t, "pause", control)
			paused, err := s.Get(ctx, r.TenantID, r.ID)
			require.NoError(t, err)
			require.Equal(t, "paused", paused.State)
			require.NoError(t, s.Control(ctx, r.TenantID, r.ID, "resume"))
			require.NoError(t, s.Control(ctx, r.TenantID, r.ID, "cancel"))
			_, _, err = s.Begin(ctx, r.TenantID, r.ID, r.Owner, 0, "{}")
			require.ErrorIs(t, err, ErrCanceled)
			require.NoError(t, s.Finish(ctx, r.TenantID, r.ID, r.Owner, false))
			canceled, err := s.Get(ctx, r.TenantID, r.ID)
			require.NoError(t, err)
			require.Equal(t, "canceled", canceled.State)
			// Missing admission sentinel must fail closed, independent of Redis.
			require.NoError(t, db.Exec("DELETE FROM evaluation_run_admission").Error)
			_, err = s.Claim(ctx, 8, ids[7])
			require.Error(t, err)
		})
	}
}
