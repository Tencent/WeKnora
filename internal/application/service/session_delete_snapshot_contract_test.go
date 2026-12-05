package service

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Wrap the real repository at the enumeration boundary, not its delete SQL.
// Inserts after the returned snapshot deterministically exercise the race.
type deleteSnapshotRepository struct {
	interfaces.SessionRepository
	listErr      error
	afterList    func()
	listed       int
	broadDeletes int
}

func (r *deleteSnapshotRepository) GetByTenantID(
	ctx context.Context, tenantID uint64, userID string,
) ([]*types.Session, error) {
	if r.listErr != nil {
		return nil, r.listErr
	}
	rows, err := r.SessionRepository.GetByTenantID(ctx, tenantID, userID)
	if err != nil {
		return nil, err
	}
	r.listed = len(rows)
	if r.afterList != nil {
		r.afterList()
	}
	return rows, nil
}

func (r *deleteSnapshotRepository) DeleteAllByTenantID(
	ctx context.Context, tenantID uint64, userID string,
) (int64, error) {
	r.broadDeletes++
	return r.SessionRepository.DeleteAllByTenantID(ctx, tenantID, userID)
}

func newDeleteSnapshotFixture(
	t *testing.T, backend string,
) (*sessionService, *gorm.DB, *fakeForkSessionSnapshotDeleter) {
	t.Helper()
	if backend == "sqlite" {
		svc, db, snapshots := newSessionServiceForForkDeleteTest(t)
		pool, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, pool.Close()) })
		return svc, db, snapshots
	}
	dsn := os.Getenv("KNOWHUB_SESSION_DELETE_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("NOT_RUN: isolated PostgreSQL DSN not configured")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid isolated PostgreSQL configuration")
	}
	if cfg.Database != "weknora_session_delete_test" || (cfg.Host != "127.0.0.1" && cfg.Host != "localhost") {
		t.Fatal("refusing non-isolated PostgreSQL database")
	}
	adminSQL := stdlib.OpenDB(*cfg)
	admin, err := gorm.Open(postgres.New(postgres.Config{Conn: adminSQL}), &gorm.Config{})
	require.NoError(t, err)
	schema := "kh_delete_" + uuid.NewString()[:8]
	quoted := pgx.Identifier{schema}.Sanitize()
	require.NoError(t, admin.Exec("CREATE SCHEMA "+quoted).Error)
	var scopedSQL interface{ Close() error }
	t.Cleanup(func() {
		if scopedSQL != nil {
			if err := scopedSQL.Close(); err != nil {
				t.Error("private schema connection close failed")
			}
		}
		if err := admin.Exec("DROP SCHEMA " + quoted + " CASCADE").Error; err != nil {
			t.Error("private test schema cleanup failed")
		}
		if err := adminSQL.Close(); err != nil {
			t.Error("test admin connection close failed")
		}
	})
	scoped := cfg.Copy()
	if scoped.RuntimeParams == nil {
		scoped.RuntimeParams = map[string]string{}
	}
	scoped.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*scoped)
	scopedSQL = pool
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}),
		&gorm.Config{DisableForeignKeyConstraintWhenMigrating: true})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&types.Session{}, &types.ForkSnapshotLease{}))
	snapshots := &fakeForkSessionSnapshotDeleter{}
	svc := &sessionService{
		sessionRepo: repository.NewSessionRepository(db), messageRepo: deleteForkMessageRepo{},
		webSearchStateRepo: deleteForkWebSearchState{}, forkSnapshots: snapshots,
	}
	return svc, db, snapshots
}

func TestDeleteAllSessionsUsesListedSnapshot(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			cases := []string{"list_failure", "new_session_after_list", "new_session_after_empty_list"}
			for _, scenario := range cases {
				t.Run(scenario, func(t *testing.T) {
					runDeleteSnapshotCase(t, backend, scenario)
				})
			}
		})
	}
}

func runDeleteSnapshotCase(t *testing.T, backend, scenario string) {
	t.Helper()
	svc, db, snapshots := newDeleteSnapshotFixture(t, backend)
	ctx := testSessionScopeContext(1, "u1")
	ids := map[string]string{}
	for _, name := range []string{"old", "new", "other_owner", "other_tenant"} {
		ids[name] = uuid.NewString()
	}
	create := func(name, owner string, tenant uint64, bootstrap *types.ForkBootstrap) {
		row := &types.Session{
			ID: ids[name], TenantID: tenant, UserID: owner, Title: name, ForkBootstrap: bootstrap,
		}
		require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(row).Error)
	}
	create("other_owner", "u2", 1, nil)
	create("other_tenant", "u1", 2, nil)
	bootstrap := &types.ForkBootstrap{
		SnapshotID: "shared-after-list", CommitSHA: "sha", SourceSandboxID: "fixture",
		CreatedAt: time.Now().UTC(),
	}
	if scenario != "new_session_after_empty_list" {
		create("old", "u1", 1, bootstrap)
	}
	wrapper := &deleteSnapshotRepository{SessionRepository: svc.sessionRepo}
	listErr := errors.New("controlled enumeration failure")
	if scenario == "list_failure" {
		wrapper.listErr = listErr
	} else {
		wrapper.afterList = func() { create("new", "u1", 1, bootstrap) }
	}
	svc.sessionRepo = wrapper

	err := svc.DeleteAllSessions(ctx)
	expectedListed := 1
	if scenario != "new_session_after_list" {
		expectedListed = 0
	}
	require.Equal(t, expectedListed, wrapper.listed, "enumeration fixture must establish the intended boundary")
	var remaining []types.Session
	require.NoError(t, db.Find(&remaining).Error)
	actualIDs := make([]string, 0, len(remaining))
	for _, row := range remaining {
		actualIDs = append(actualIDs, row.ID)
	}
	retained := "new"
	if scenario == "list_failure" {
		retained = "old"
	}
	require.ElementsMatch(t, []string{ids[retained], ids["other_owner"], ids["other_tenant"]}, actualIDs,
		"session rows outside the authorized deletion snapshot changed")
	require.Zero(t, wrapper.broadDeletes, "snapshot deletion must never fall through to a tenant-wide delete")
	require.Empty(t, snapshots.forkDeleted, "a retained session still owns the provider snapshot")
	if scenario == "list_failure" {
		require.ErrorIs(t, err, listErr)
	} else {
		require.NoError(t, err)
	}
}

func TestSessionSnapshotBatchDeleteBoundsAndRollsBack(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres"} {
		t.Run(backend, func(t *testing.T) {
			for _, scenario := range []string{"large_snapshot", "second_window_failure"} {
				t.Run(scenario, func(t *testing.T) {
					runBatchDeleteWindowCase(t, backend, scenario)
				})
			}
		})
	}
}

func runBatchDeleteWindowCase(t *testing.T, backend, scenario string) {
	t.Helper()
	svc, db, _ := newDeleteSnapshotFixture(t, backend)
	first, last, otherOwner, otherTenant := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	rows := []types.Session{
		{ID: first, TenantID: 1, UserID: "u1", Title: "first"},
		{ID: last, TenantID: 1, UserID: "u1", Title: "last"},
		{ID: otherOwner, TenantID: 1, UserID: "u2", Title: "other owner"},
		{ID: otherTenant, TenantID: 2, UserID: "u1", Title: "other tenant"},
	}
	require.NoError(t, db.Session(&gorm.Session{SkipHooks: true}).Create(&rows).Error)
	count := 65536 // Actual PostgreSQL extended-protocol bind limit, not a mocked query.
	if scenario == "second_window_failure" {
		count = 501
	}
	ids := make([]string, count)
	for i := range ids {
		ids[i] = "missing-session"
	}
	ids[0], ids[len(ids)-1] = first, last
	// Foreign scopes are deliberately present in separate positions/windows.
	ids[1], ids[len(ids)-2] = otherOwner, otherTenant
	failure := errors.New("controlled second deletion window failure")
	deleteCalls := 0
	name := "snapshot-window-" + uuid.NewString()
	require.NoError(t, db.Callback().Delete().Before("gorm:delete").Register(name, func(tx *gorm.DB) {
		deleteCalls++
		if scenario == "second_window_failure" && deleteCalls == 2 {
			require.ErrorIs(t, tx.AddError(failure), failure)
		}
	}))
	t.Cleanup(func() { require.NoError(t, db.Callback().Delete().Remove(name)) })
	affected, err := svc.sessionRepo.BatchDelete(testSessionScopeContext(1, "u1"), 1, "u1", ids)
	var remaining []types.Session
	require.NoError(t, db.Find(&remaining).Error)
	actual := make([]string, 0, len(remaining))
	for _, row := range remaining {
		actual = append(actual, row.ID)
	}
	if scenario == "second_window_failure" {
		require.ErrorIs(t, err, failure, "second deletion window must be reached")
		require.Zero(t, affected, "rolled-back deletion must report no committed rows")
		require.ElementsMatch(t, []string{first, last, otherOwner, otherTenant}, actual,
			"a later-window failure must roll back the complete authorized snapshot")
		return
	}
	require.NoError(t, err, "large authorized snapshots must not exceed driver bind limits")
	require.EqualValues(t, 2, affected)
	require.Greater(t, deleteCalls, 1, "snapshot deletion must use bounded windows")
	require.ElementsMatch(t, []string{otherOwner, otherTenant}, actual)
}
