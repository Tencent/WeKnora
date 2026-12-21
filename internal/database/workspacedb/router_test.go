package workspacedb

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func primaryDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.Exec(`CREATE TABLE tenants (
		id INTEGER PRIMARY KEY, workspace_store_config TEXT, data_store_mode TEXT, deleted_at DATETIME)`).Error)
	require.NoError(t, db.Exec(`INSERT INTO tenants (id) VALUES (7), (8)`).Error)
	return db
}

func setMode(t *testing.T, db *gorm.DB, tenantID uint64, mode string) {
	t.Helper()
	require.NoError(t, db.Exec("UPDATE tenants SET data_store_mode = ? WHERE id = ?", mode, tenantID).Error)
}

// storePool builds a dedicated-store pool over a throwaway SQLite handle so
// eviction and closing can be exercised without a PostgreSQL server.
func storePool(t *testing.T, tenantID uint64) (*pool, *sql.DB) {
	t.Helper()
	sqlDB, err := sql.Open("sqlite3", ":memory:")
	require.NoError(t, err)
	gormDB, err := gorm.Open(sqlite.Dialector{Conn: sqlDB}, &gorm.Config{})
	require.NoError(t, err)
	return &pool{db: gormDB, sqlDB: sqlDB, tenantID: tenantID, addr: "store:5432"}, sqlDB
}

func TestCapabilitiesRetrievalReady(t *testing.T) {
	cases := []struct {
		name    string
		caps    *Capabilities
		ready   bool
		missing []string
	}{
		{"nil", nil, false, []string{"vector", "pg_search"}},
		{"no_extensions", &Capabilities{}, false, []string{"vector", "pg_search"}},
		{"vector_only", &Capabilities{Vector: true}, false, []string{"pg_search"}},
		{"paradedb", &Capabilities{Vector: true, Keyword: "pg_search"}, true, nil},
		{"unsupported_backend", &Capabilities{
			Vector: true, Keyword: "unsupported",
		}, false, []string{"pg_search"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.ready, tc.caps.RetrievalReady())
			require.Equal(t, tc.missing, tc.caps.Missing())
		})
	}
}

// ID-only lookups derive the tenant from the chunk ID and call For with the
// result, so an unknown or undecided tenant must never fail.
func TestUndecidedAndUnknownWorkspacesResolveToPrimary(t *testing.T) {
	db := primaryDB(t)
	r := NewRouter(db)

	for _, tenantID := range []uint64{0, 7, 99999} {
		got, err := r.For(context.Background(), tenantID)
		require.NoError(t, err)
		require.Same(t, db, got)
		got, dedicated, err := r.Dedicated(context.Background(), tenantID)
		require.NoError(t, err)
		require.Same(t, db, got)
		require.False(t, dedicated)
	}
	require.Empty(t, r.Stats().Pools,
		"an undecided workspace may be bound by another replica at any moment")
}

func TestDedicatedModeWithoutConfigFailsClosed(t *testing.T) {
	db := primaryDB(t)
	setMode(t, db, 7, types.DataStoreDedicated)
	r := NewRouter(db)

	_, err := r.For(context.Background(), 7)
	require.ErrorContains(t, err, "no store configuration")
	require.Empty(t, r.Stats().Pools,
		"a broken dedicated binding must never fall back to the primary DB")
}

func TestUnknownModeFailsClosed(t *testing.T) {
	db := primaryDB(t)
	setMode(t, db, 7, "sharded")
	r := NewRouter(db)

	_, err := r.For(context.Background(), 7)
	require.ErrorContains(t, err, "unknown data store mode")
}

// A workspace on the primary database holds no pool, so it must never be
// counted against the dedicated-pool budget: every pre-existing workspace is
// in this state, and exhausting the budget would break them all.
func TestPrimaryWorkspacesNeverExhaustPoolBudget(t *testing.T) {
	t.Setenv(MaxStoresEnv, "1")
	db := primaryDB(t)
	setMode(t, db, 7, types.DataStorePrimary)
	setMode(t, db, 8, types.DataStorePrimary)
	r := NewRouter(db)

	for _, tenantID := range []uint64{7, 8, 7} {
		got, err := r.For(context.Background(), tenantID)
		require.NoError(t, err)
		require.Same(t, db, got)
	}
	require.Empty(t, r.Stats().Pools)
}

func TestEvictedPoolIsClosedOnceUnused(t *testing.T) {
	t.Setenv(MaxStoresEnv, "1")
	r := NewRouter(primaryDB(t)).(*router)

	stale, staleSQL := storePool(t, 7)
	t.Cleanup(func() { _ = staleSQL.Close() })
	require.NoError(t, r.install(stale))
	stale.lastUsed = time.Now().Add(-2 * r.idleTTL)

	// A long publication transaction still holds a connection of the stale pool.
	held, err := staleSQL.Conn(context.Background())
	require.NoError(t, err)

	fresh, freshSQL := storePool(t, 8)
	t.Cleanup(func() { _ = freshSQL.Close() })
	require.NoError(t, r.install(fresh))

	stats := r.Stats()
	require.Len(t, stats.Pools, 1)
	require.Equal(t, uint64(8), stats.Pools[0].TenantID)
	require.Equal(t, 1, stats.Retiring)
	require.Equal(t, 1, stats.Retired)
	require.NoError(t, staleSQL.Ping(), "an in-use pool must stay open")

	require.NoError(t, held.Close())
	r.Stats()
	require.Error(t, staleSQL.Ping(), "the pool must be closed once no request holds a connection")
	require.Zero(t, r.Stats().Retiring)
	require.NoError(t, freshSQL.Ping())
}

func TestPoolBudgetExhaustedWhenDedicatedPoolsAreActive(t *testing.T) {
	t.Setenv(MaxStoresEnv, "1")
	r := NewRouter(primaryDB(t)).(*router)

	kept, keptSQL := storePool(t, 7)
	t.Cleanup(func() { _ = keptSQL.Close() })
	require.NoError(t, r.install(kept))

	extra, extraSQL := storePool(t, 8)
	t.Cleanup(func() { _ = extraSQL.Close() })
	err := r.install(extra)
	require.True(t, errors.Is(err, ErrStoreBudgetExhausted), "got %v", err)

	stats := r.Stats()
	require.Equal(t, 1, stats.MaxStores)
	require.Len(t, stats.Pools, 1)
	require.Equal(t, uint64(7), stats.Pools[0].TenantID)
	require.Equal(t, "store:5432", stats.Pools[0].Addr)
	require.WithinDuration(t, time.Now(), stats.Pools[0].LastUsed, time.Minute)
	require.Zero(t, stats.Retired)
}
