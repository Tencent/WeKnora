package modelgov

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/Tencent/WeKnora/migrations"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type modelRepo struct {
	interfaces.ModelRepository
	rows []*types.Model
}

func (m modelRepo) List(
	_ context.Context, tenant uint64, _ types.ModelType, _ types.ModelSource,
) ([]*types.Model, error) {
	var out []*types.Model
	for _, r := range m.rows {
		if r.TenantID == tenant || r.IsBuiltin {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m modelRepo) GetByID(ctx context.Context, tenant uint64, id string) (*types.Model, error) {
	rows, _ := m.List(ctx, tenant, "", "")
	for _, r := range rows {
		if r.ID == id {
			return r, nil
		}
	}
	return nil, nil
}

func testStore(t *testing.T, pg bool) *Service {
	t.Helper()
	var db *gorm.DB
	var migration []byte
	var err error
	if pg {
		dsn := os.Getenv("WEKNORA_GOVERNANCE_TEST_POSTGRES_DSN")
		if dsn == "" {
			dsn = os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
		}
		if dsn == "" {
			t.Skip("no PostgreSQL test DSN")
		}
		admin, err := gorm.Open(postgres.Open(dsn))
		require.NoError(t, err)
		schema := "gov_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		require.NoError(t, admin.Exec("CREATE SCHEMA "+schema).Error)
		t.Cleanup(func() {
			require.NoError(t, admin.Exec("DROP SCHEMA "+schema+" CASCADE").Error)
			conn, _ := admin.DB()
			_ = conn.Close()
		})
		if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
			uri, err := url.Parse(dsn)
			require.NoError(t, err)
			q := uri.Query()
			q.Set("search_path", schema)
			uri.RawQuery = q.Encode()
			dsn = uri.String()
		} else {
			dsn += " search_path=" + schema
		}
		db, err = gorm.Open(postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true}))
		require.NoError(t, err)
		migration, err = migrations.VersionedFS.ReadFile("versioned/000145_model_governance.up.sql")
		require.NoError(t, err)
	} else {
		db, err = gorm.Open(sqlite.Open(":memory:"))
		require.NoError(t, err)
		migration, err = migrations.SQLiteFS.ReadFile("sqlite/000059_model_governance.up.sql")
		require.NoError(t, err)
	}
	conn, err := db.DB()
	require.NoError(t, err)
	if !pg {
		conn.SetMaxOpenConns(1)
	}
	t.Cleanup(func() { _ = conn.Close() })
	require.NoError(t, db.Exec(string(migration)).Error)
	probe, err := migrations.VersionedFS.ReadFile("versioned/000149_model_circuit_probe.up.sql")
	if !pg {
		probe, err = migrations.SQLiteFS.ReadFile("sqlite/000063_model_circuit_probe.up.sql")
	}
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(probe)).Error)
	return New(db, modelRepo{rows: []*types.Model{
		{ID: "first", TenantID: 1, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
		{ID: "second", TenantID: 1, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
		{
			ID: "third", IsBuiltin: true, TenantID: 10000,
			Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive,
		},
		{ID: "theirs", TenantID: 2, Type: types.ModelTypeKnowledgeQA, Status: types.ModelStatusActive},
	}})
}

func testContext(t *testing.T) context.Context {
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = types.WithSessionID(ctx, "session")
	ctx = types.WithModelActivity(ctx, types.ModelActivity{KBID: "kb", TaskID: "task", Source: "wiki"})
	ctx = types.WithPrincipal(ctx, types.Principal{
		Type: types.PrincipalEmbedUser, ID: "测试用户-" + uuid.NewString() + uuid.NewString(),
	})
	return types.WithAuditAPIKey(ctx, types.AuditAPIKey{ID: 11, Name: "private-key-name"})
}

func TestConcurrentReservation(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s := testStore(t, pg)
			ctx := testContext(t)
			clock := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC)
			s.now = func() time.Time { return clock }
			p := Policy{TenantID: 1, Budgets: []Budget{
				{"kb", "kb", "day", "tokens", 120, 80, true},
				{"tenant", "", "month", "USD", 200, 80, true},
				{"api_key", "11", "day", "calls", 3, 50, false},
			}, Prices: map[string]Price{"first": {Currency: "USD", Input: 1, Output: 3, CacheRead: .5}}}
			saved, err := s.Save(ctx, p)
			require.NoError(t, err)
			_, err = s.Save(ctx, p)
			require.ErrorIs(t, err, ErrConflict)
			require.Equal(t, int64(1), saved.Revision)
			model := target{id: "first", tenant: 1, kind: "chat"}
			var wg sync.WaitGroup
			var denied atomic.Int32
			admissions := make(chan *ticket, 16)
			for range 16 {
				wg.Go(func() {
					a, err := s.begin(ctx, model, estimate(40, 20), sequence{})
					switch {
					case errors.Is(err, ErrBudget):
						denied.Add(1)
					case err != nil:
						t.Error(err)
					default:
						admissions <- a
					}
				})
			}
			wg.Wait()
			close(admissions)
			require.Equal(t, int32(14), denied.Load())
			read := func() Report {
				r, err := s.Usage(ctx, 1, Filter{Group: "principal"})
				require.NoError(t, err)
				return r
			}
			r := read()
			require.Equal(t, int64(2), r.Daily[0].Pending)
			require.Equal(t, int64(120), r.Balances[0].Used)
			require.Equal(t, int64(200), r.Balances[1].Used)
			require.True(t, r.Balances[2].Alert)
			require.Contains(t, r.Groups[0].Key, "测试用户")
			require.Len(t, r.Recent, 16)
			for a := range admissions {
				u := reported(types.TokenUsage{PromptTokens: 20, CompletionTokens: 10, CacheReadTokens: 10})
				require.NoError(t, a.settle(ctx, u, nil))
				require.NoError(t, a.settle(ctx, u, nil))
			}
			r = read()
			require.Equal(t, int64(60), r.Balances[0].Used)
			require.Equal(t, int64(90), r.Balances[1].Used)
			require.Equal(t, int64(90), r.Daily[0].CostMicros)
			require.Equal(t, int64(14), r.Daily[0].Blocked)
			require.Equal(t, int64(2), r.Daily[0].Calls)
			a, err := s.begin(ctx, model, estimate(40, 20), sequence{})
			require.NoError(t, err)
			clock = clock.Add(time.Minute)
			require.NoError(t, a.settle(ctx, usage{}, context.Canceled))
			require.Zero(t, read().Balances[1].Used)
			other, err := s.Usage(ctx, 2, Filter{})
			require.NoError(t, err)
			require.Empty(t, other.Daily)
			global, err := s.Platform(ctx, Filter{})
			require.NoError(t, err)
			require.Empty(t, global.Recent)
			require.Equal(t, "1", global.Groups[0].Key)
			b, err := json.Marshal(r)
			require.NoError(t, err)
			require.NotContains(t, string(b), "private-key-name")
		})
	}
}

// TestCircuitAdmitsOneProbeAfterCooldown verifies that an expired circuit
// lets a single probe reach the primary while concurrent calls keep failing
// over, instead of the whole backlog stampeding a possibly still-broken model.
func TestCircuitAdmitsOneProbeAfterCooldown(t *testing.T) {
	for _, pg := range []bool{false, true} {
		name := "sqlite"
		if pg {
			name = "postgres"
		}
		t.Run(name, func(t *testing.T) {
			s := testStore(t, pg)
			ctx := testContext(t)
			clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			s.now = func() time.Time { return clock }
			_, err := s.Save(ctx, Policy{TenantID: 1, Routes: []Route{
				{Primary: "first", Backups: []string{"second"}, Threshold: 1, Cooldown: 30, Timeout: 1},
			}})
			require.NoError(t, err)
			model := target{id: "first", tenant: 1, kind: "chat"}

			// One transient failure trips the breaker for the 30s cooldown.
			trip, err := s.begin(ctx, model, estimate(40, 20), sequence{})
			require.NoError(t, err)
			require.NoError(t, trip.settle(ctx, usage{}, context.DeadlineExceeded))
			_, err = s.begin(ctx, model, estimate(40, 20), sequence{})
			require.ErrorIs(t, err, ErrCircuit)

			// burst sends concurrent calls and returns the admitted ones.
			burst := func(n int) []*ticket {
				var mu sync.Mutex
				var admitted []*ticket
				var wg sync.WaitGroup
				for range n {
					wg.Go(func() {
						a, err := s.begin(ctx, model, estimate(40, 20), sequence{})
						switch {
						case err == nil:
							mu.Lock()
							admitted = append(admitted, a)
							mu.Unlock()
						case !errors.Is(err, ErrCircuit):
							t.Error(err)
						}
					})
				}
				wg.Wait()
				return admitted
			}

			// After the cooldown only one call probes; the rest keep failing over.
			clock = clock.Add(31 * time.Second)
			probes := burst(50)
			require.Len(t, probes, 1, "only one probe may reach the recovering primary")

			// A failed probe reopens the circuit for another cooldown.
			require.NoError(t, probes[0].settle(ctx, usage{}, context.DeadlineExceeded))
			require.Empty(t, burst(10))

			// A crashed probe never settles; its lease lapses and a new probe goes.
			clock = clock.Add(31 * time.Second)
			crashed := burst(10)
			require.Len(t, crashed, 1)
			require.Empty(t, burst(10))
			clock = clock.Add(31 * time.Second)
			probes = burst(10)
			require.Len(t, probes, 1)

			// A superseded probe's late failure leaves the current lease alone.
			require.NoError(t, crashed[0].settle(ctx, usage{}, context.DeadlineExceeded))
			require.Empty(t, burst(10))

			// A successful probe closes the circuit for everyone.
			require.NoError(t, probes[0].settle(ctx, usage{}, nil))
			require.Len(t, burst(10), 10)

			// A probe that outlives its lease (e.g. a long stream) still closes the
			// circuit when it succeeds after a second probe took the lease over.
			reopen, err := s.begin(ctx, model, estimate(40, 20), sequence{})
			require.NoError(t, err)
			require.NoError(t, reopen.settle(ctx, usage{}, context.DeadlineExceeded))
			clock = clock.Add(31 * time.Second)
			slow := burst(10)
			require.Len(t, slow, 1)
			clock = clock.Add(31 * time.Second)
			require.Len(t, burst(10), 1, "the lapsed lease admits a second probe")
			require.NoError(t, slow[0].settle(ctx, usage{}, nil))
			require.Len(t, burst(10), 10)
		})
	}
}

func TestUnknownAndCurrency(t *testing.T) {
	s := testStore(t, false)
	ctx := testContext(t)
	p := Policy{TenantID: 1, Budgets: []Budget{{"tenant", "", "month", "CNY", 10, 50, true}}}
	_, err := s.Save(ctx, p)
	require.NoError(t, err)
	model := target{id: "first", tenant: 1, kind: "chat"}
	_, err = s.begin(ctx, model, estimate(1, 1), sequence{})
	require.ErrorIs(t, err, ErrUnpriced)
	model.rate = Price{Currency: "CNY", Input: 1, Output: 1}
	a, err := s.begin(ctx, model, estimate(1, 9), sequence{})
	require.NoError(t, err)
	a.finish(ctx, usage{}, &api.HTTPError{StatusCode: 429})
	a, err = s.begin(ctx, model, estimate(1, 9), sequence{})
	require.NoError(t, err)
	a.finish(ctx, usage{}, nil)
	_, err = s.begin(ctx, model, estimate(1, 9), sequence{})
	require.ErrorIs(t, err, ErrBudget)
	r, err := s.Usage(ctx, 1, Filter{})
	require.NoError(t, err)
	require.Equal(t, int64(10), r.Balances[0].Used)
	require.Equal(t, int64(2), r.Daily[0].Unknown)
	require.Zero(t, r.Daily[0].CostMicros)
}
