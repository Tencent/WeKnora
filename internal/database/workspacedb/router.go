// Package workspacedb owns the routing between the primary (control-plane)
// database and workspace-owned databases that hold the knowledge content
// plane (chunks, chunk_revisions, chunk_images, embeddings).
package workspacedb

import (
	"container/list"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/sync/singleflight"
	"gorm.io/gorm"
)

const (
	// MaxStoresEnv bounds the number of cached dedicated connection pools.
	MaxStoresEnv = "WORKSPACE_STORE_MAX_STORES"

	// DefaultMaxStores bounds connection-pool growth across all workspaces:
	// each pool keeps its own 20-connection ceiling (openStore). Only
	// workspaces with a dedicated store are counted; a workspace on the
	// primary database never holds a pool of its own.
	DefaultMaxStores = 64
	// DefaultStoreIdleTTL is how long a cached pool must be unused before the
	// router may evict it to make room for another workspace.
	DefaultStoreIdleTTL = 30 * time.Minute
)

// ErrStoreBudgetExhausted is returned when a new dedicated store cannot be
// opened because every cached pool is still in use. It is a capacity error,
// not a transient store failure, so callers must not retry it in a tight loop.
var ErrStoreBudgetExhausted = errors.New("workspace store pool budget exhausted")

func maxStoresFromEnv() int {
	value := strings.TrimSpace(os.Getenv(MaxStoresEnv))
	if value == "" {
		return DefaultMaxStores
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return DefaultMaxStores
	}
	return n
}

// PoolStats describes one cached dedicated connection pool. Addr holds only
// the configured address, never credentials.
type PoolStats struct {
	TenantID uint64
	Addr     string
	LastUsed time.Time
}

// Stats is the router's operational snapshot. Retired counts pools removed
// from the cache; they are closed as soon as no request holds a connection.
type Stats struct {
	MaxStores int
	Retiring  int
	Retired   int
	Pools     []PoolStats
}

// Router resolves the database that holds a workspace's knowledge content.
// Workspaces without a dedicated store receive the primary connection. The
// tenantID is always the owner of the data, never an ambient request scope.
//
// A data-store decision is terminal (see types.Tenant.DataStoreMode), so the
// router caches it for the life of the process without cross-replica
// invalidation. An undecided workspace is never cached: another replica may
// bind it at any moment.
type Router interface {
	// For returns the database for tenantID, or the primary DB when the
	// workspace has no dedicated store.
	For(ctx context.Context, tenantID uint64) (*gorm.DB, error)
	// Dedicated reports whether tenantID has its own DB.
	Dedicated(ctx context.Context, tenantID uint64) (*gorm.DB, bool, error)
	// Stats returns the operational snapshot.
	Stats() Stats
}

type tenantBinding struct {
	ID                   uint64                 `gorm:"column:id"`
	WorkspaceStoreConfig types.ConnectionConfig `gorm:"column:workspace_store_config"`
	DataStoreMode        *string                `gorm:"column:data_store_mode"`
}

// pool is one cached dedicated store. A handle obtained from For stays valid
// for its caller: eviction only happens after the pool has been idle for
// idleTTL, and the underlying sql.DB is not closed while a connection is
// checked out.
type pool struct {
	db       *gorm.DB
	sqlDB    *sql.DB
	tenantID uint64
	addr     string
	lastUsed time.Time
	elem     *list.Element
}

type router struct {
	main *gorm.DB

	mu        sync.Mutex
	pools     map[uint64]*pool
	primary   map[uint64]struct{}
	lru       *list.List // front = most recently used
	retiring  []*pool
	retired   int
	sf        singleflight.Group
	maxStores int
	idleTTL   time.Duration
}

// NewRouter builds a router over the app's primary database connection.
func NewRouter(main *gorm.DB) Router {
	return &router{
		main:      main,
		pools:     make(map[uint64]*pool),
		primary:   make(map[uint64]struct{}),
		lru:       list.New(),
		maxStores: maxStoresFromEnv(),
		idleTTL:   DefaultStoreIdleTTL,
	}
}

func (r *router) For(ctx context.Context, tenantID uint64) (*gorm.DB, error) {
	if tenantID == 0 {
		return r.main, nil
	}
	if p := r.lookup(tenantID); p != nil {
		return p.db, nil
	}
	if r.isPrimary(tenantID) {
		return r.main, nil
	}

	key := strconv.FormatUint(tenantID, 10)
	value, err, _ := r.sf.Do(key, func() (interface{}, error) {
		if p := r.lookup(tenantID); p != nil {
			return p.db, nil
		}

		var binding tenantBinding
		queryErr := r.main.WithContext(ctx).Model(&types.Tenant{}).
			Select("id, workspace_store_config, data_store_mode").
			Where("id = ? AND deleted_at IS NULL", tenantID).
			Take(&binding).Error
		if queryErr != nil {
			if errors.Is(queryErr, gorm.ErrRecordNotFound) {
				return r.main, nil
			}
			return nil, fmt.Errorf("load workspace store binding for tenant %d: %w", tenantID, queryErr)
		}
		if binding.DataStoreMode == nil {
			return r.main, nil
		}

		switch *binding.DataStoreMode {
		case types.DataStorePrimary:
			// Terminal and pool-less: remembered so later calls skip the
			// tenants lookup, but never counted against the pool budget.
			r.mu.Lock()
			r.primary[tenantID] = struct{}{}
			r.mu.Unlock()
			return r.main, nil
		case types.DataStoreDedicated:
			// Fail loud instead of falling back to the primary DB: a dedicated
			// workspace's content must never be written there.
			if binding.WorkspaceStoreConfig.Addr == "" {
				return nil, fmt.Errorf(
					"workspace %d is dedicated but has no store configuration", tenantID)
			}
			db, sqlDB, err := OpenConnection(binding.WorkspaceStoreConfig)
			if err != nil {
				return nil, fmt.Errorf("open workspace store for tenant %d: %w", tenantID, err)
			}
			if err := r.install(&pool{
				db: db, sqlDB: sqlDB, tenantID: tenantID, addr: binding.WorkspaceStoreConfig.Addr,
			}); err != nil {
				// The pool was just opened and is not visible to any caller yet,
				// so closing it here is safe.
				_ = sqlDB.Close()
				return nil, err
			}
			return db, nil
		default:
			return nil, fmt.Errorf("workspace %d has unknown data store mode %q", tenantID, *binding.DataStoreMode)
		}
	})
	if err != nil {
		return nil, err
	}
	return value.(*gorm.DB), nil
}

func (r *router) Dedicated(ctx context.Context, tenantID uint64) (*gorm.DB, bool, error) {
	db, err := r.For(ctx, tenantID)
	if err != nil {
		return nil, false, err
	}
	return db, db != r.main, nil
}

func (r *router) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeRetiringLocked()
	stats := Stats{
		MaxStores: r.maxStores,
		Retiring:  len(r.retiring),
		Retired:   r.retired,
		Pools:     make([]PoolStats, 0, len(r.pools)),
	}
	for _, p := range r.pools {
		stats.Pools = append(stats.Pools, PoolStats{
			TenantID: p.tenantID,
			Addr:     p.addr,
			LastUsed: p.lastUsed,
		})
	}
	sort.Slice(stats.Pools, func(i, j int) bool {
		return stats.Pools[i].TenantID < stats.Pools[j].TenantID
	})
	return stats
}

func (r *router) isPrimary(tenantID uint64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.primary[tenantID]
	return ok
}

func (r *router) lookup(tenantID uint64) *pool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.pools[tenantID]
	if !ok {
		return nil
	}
	p.lastUsed = time.Now()
	r.lru.MoveToFront(p.elem)
	return p
}

func (r *router) install(p *pool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closeRetiringLocked()
	if existing, ok := r.pools[p.tenantID]; ok {
		existing.lastUsed = time.Now()
		r.lru.MoveToFront(existing.elem)
		return nil
	}
	if len(r.pools) >= r.maxStores && !r.evictIdleLocked() {
		return ErrStoreBudgetExhausted
	}
	p.lastUsed = time.Now()
	p.elem = r.lru.PushFront(p)
	r.pools[p.tenantID] = p
	return nil
}

// evictIdleLocked removes the least recently used pool once it has been idle
// long enough. The LRU is ordered by last use, so only the back element needs
// checking: a pool nearer the front can never be idle longer.
func (r *router) evictIdleLocked() bool {
	e := r.lru.Back()
	if e == nil {
		return false
	}
	p, ok := e.Value.(*pool)
	if !ok || time.Since(p.lastUsed) < r.idleTTL {
		return false
	}
	r.retireLocked(p)
	return true
}

// retireLocked drops a pool from the cache. A request may still hold a
// connection from a long publication transaction, so the pool joins the
// retiring list and is closed by closeRetiringLocked once it is unused.
func (r *router) retireLocked(p *pool) {
	delete(r.pools, p.tenantID)
	r.lru.Remove(p.elem)
	p.elem = nil
	r.retired++
	if p.sqlDB != nil {
		r.retiring = append(r.retiring, p)
	}
}

func (r *router) closeRetiringLocked() {
	kept := r.retiring[:0]
	for _, p := range r.retiring {
		if p.sqlDB.Stats().InUse == 0 {
			_ = p.sqlDB.Close()
			continue
		}
		kept = append(kept, p)
	}
	r.retiring = kept
}
