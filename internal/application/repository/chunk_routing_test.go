package repository

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/chunkid"
	"github.com/Tencent/WeKnora/internal/database/workspacedb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// stubRouter maps each tenant to an explicit DB handle and records which
// tenants a lookup consulted. It stands in for workspacedb.Router without needing
// a live PostgreSQL instance.
type stubRouter struct {
	main   *gorm.DB
	stores map[uint64]*gorm.DB
	calls  map[uint64]int
}

func (r *stubRouter) For(_ context.Context, tenantID uint64) (*gorm.DB, error) {
	r.calls[tenantID]++
	if db, ok := r.stores[tenantID]; ok {
		return db, nil
	}
	return r.main, nil
}

func (r *stubRouter) Dedicated(ctx context.Context, tenantID uint64) (*gorm.DB, bool, error) {
	db, err := r.For(ctx, tenantID)
	return db, db != r.main, err
}

func (r *stubRouter) Stats() workspacedb.Stats { return workspacedb.Stats{} }

func newRoutingRepo(t *testing.T) (*chunkRepository, *gorm.DB, *gorm.DB, *stubRouter) {
	t.Helper()
	main := setupChunkTestDB(t)
	store := setupChunkTestDB(t)
	r := &stubRouter{
		main:   main,
		stores: map[uint64]*gorm.DB{7: store},
		calls:  make(map[uint64]int),
	}
	return NewChunkRepositoryWithRouter(main, r).(*chunkRepository), main, store, r
}

func insertRoutingChunk(t *testing.T, db *gorm.DB, id string, tenantID uint64) {
	t.Helper()
	chunk := makeChunk("kb", "doc", types.ChunkTypeText)
	chunk.ID = id
	chunk.TenantID = tenantID
	require.NoError(t, db.Create(chunk).Error)
}

func TestConnForIDsPartitionsByChunkIDPrefix(t *testing.T) {
	repo, main, store, _ := newRoutingRepo(t)
	legacy := uuid.NewString()
	routed7 := chunkid.New(7)
	routedUnbound := chunkid.New(99)

	groups, err := repo.connForIDs(context.Background(), []string{legacy, routed7, routedUnbound})
	require.NoError(t, err)
	require.Len(t, groups, 3)
	require.Equal(t, uint64(0), groups[0].tenantID)
	require.False(t, groups[0].routed)
	require.Same(t, main, groups[0].db)
	require.Equal(t, []string{legacy}, groups[0].ids)

	require.Equal(t, uint64(7), groups[1].tenantID)
	require.True(t, groups[1].routed)
	require.Same(t, store, groups[1].db)
	require.Equal(t, []string{routed7}, groups[1].ids)

	require.Equal(t, uint64(99), groups[2].tenantID)
	require.True(t, groups[2].routed)
	require.Same(t, main, groups[2].db, "unbound workspace resolves to the primary DB")
}

func TestIDOnlyLookupsTouchOnlyTheStoresNamedInTheirIDs(t *testing.T) {
	repo, main, store, router := newRoutingRepo(t)
	ctx := context.Background()
	legacy := uuid.NewString()
	routed7 := chunkid.New(7)
	routed99 := chunkid.New(99)
	insertRoutingChunk(t, main, legacy, 1)
	insertRoutingChunk(t, main, routed99, 99)
	insertRoutingChunk(t, store, routed7, 7)
	// A dedicated store that is never referenced must stay untouched.
	_ = setupChunkTestDB(t)

	rows, err := repo.ListChunksByIDOnly(ctx, []string{legacy, routed7, routed99})
	require.NoError(t, err)
	require.Len(t, rows, 3)
	got := make(map[string]uint64)
	for _, row := range rows {
		got[row.ID] = row.TenantID
	}
	require.Equal(t, map[string]uint64{legacy: 1, routed7: 7, routed99: 99}, got)
	require.Equal(t, 1, router.calls[0], "legacy UUIDs go to the primary DB exactly once")
	require.Equal(t, 1, router.calls[7])
	require.Equal(t, 1, router.calls[99])
	require.Zero(t, router.calls[8], "an unrelated store must never be consulted")

	chunk, err := repo.GetChunkByIDOnly(ctx, routed7)
	require.NoError(t, err)
	require.Equal(t, routed7, chunk.ID)
	chunk, err = repo.GetChunkByIDOnly(ctx, legacy)
	require.NoError(t, err)
	require.Equal(t, legacy, chunk.ID)
	_, err = repo.GetChunkByIDOnly(ctx, chunkid.New(7))
	require.ErrorIs(t, err, ErrChunkNotFound)
}

func TestIDOnlyLookupsVerifyTenantForRoutedIDs(t *testing.T) {
	repo, main, store, _ := newRoutingRepo(t)
	ctx := context.Background()
	id := chunkid.New(7)
	// A row claiming another tenant must not be readable through tenant 7's
	// store even if its ID happens to be there.
	insertRoutingChunk(t, store, id, 8)
	// Nor through the primary DB: a routed ID is only valid in its own store.
	insertRoutingChunk(t, main, id, 7)

	_, err := repo.GetChunkByIDOnly(ctx, id)
	require.ErrorIs(t, err, ErrChunkNotFound)
	rows, err := repo.ListChunksByIDOnly(ctx, []string{id})
	require.NoError(t, err)
	require.Empty(t, rows)
	evidence, err := repo.ListChunkEvidenceByIDOnly(ctx, []string{id})
	require.NoError(t, err)
	require.Empty(t, evidence)
}

func TestListChunksByParentIDsOnlyPartitionsByParentPrefix(t *testing.T) {
	repo, main, store, router := newRoutingRepo(t)
	ctx := context.Background()
	legacyParent := uuid.NewString()
	routedParent := chunkid.New(7)
	legacyChild := makeChunk("kb", "doc", types.ChunkTypeText)
	legacyChild.ID, legacyChild.TenantID, legacyChild.ParentChunkID = uuid.NewString(), 1, legacyParent
	require.NoError(t, main.Create(legacyChild).Error)
	routedChild := makeChunk("kb", "doc", types.ChunkTypeText)
	routedChild.ID, routedChild.TenantID, routedChild.ParentChunkID = chunkid.New(7), 7, routedParent
	require.NoError(t, store.Create(routedChild).Error)

	rows, err := repo.ListChunksByParentIDsOnly(ctx, []string{legacyParent, routedParent})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, 1, router.calls[0])
	require.Equal(t, 1, router.calls[7])
}

func TestFixedConnectionRepositoryKeepsUnscopedIDOnlyBehaviour(t *testing.T) {
	db := setupChunkTestDB(t)
	repo := NewChunkRepository(db)
	ctx := context.Background()
	legacy := uuid.NewString()
	routed := chunkid.New(7)
	insertRoutingChunk(t, db, legacy, 1)
	insertRoutingChunk(t, db, routed, 7)

	rows, err := repo.ListChunksByIDOnly(ctx, []string{legacy, routed})
	require.NoError(t, err)
	require.Len(t, rows, 2, "transaction-bound repositories never consult a router")
}
