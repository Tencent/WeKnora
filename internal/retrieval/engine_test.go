package retrieval

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"

	"github.com/Tencent/WeKnora/internal/retrieval/trace"
	"github.com/Tencent/WeKnora/internal/types"
)

type fixedSearch struct {
	pool              *sql.DB
	calls, embeddings atomic.Int64
}

func (*fixedSearch) ResolveEmbeddingModelKeys(_ context.Context, bases []*types.KnowledgeBase) map[string]string {
	out := make(map[string]string, len(bases))
	for _, kb := range bases {
		out[kb.ID] = "model"
	}
	return out
}

func (f *fixedSearch) GetQueryEmbedding(ctx context.Context, _ string, _ string) ([]float32, error) {
	f.embeddings.Add(1)
	if f.pool != nil {
		// Fixed model latency; isolate serialization and connection pool overhead.
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(8 * time.Millisecond):
		}
	}
	return []float32{0.5, 0.6}, nil
}

func (f *fixedSearch) HybridSearch(
	ctx context.Context,
	id string,
	p types.SearchParams,
) ([]*types.SearchResult, error) {
	f.calls.Add(1)
	if len(p.QueryEmbedding) != 2 {
		return nil, errors.New("missing shared embedding")
	}
	if f.pool != nil {
		// A read-only, constant cost round trip. No fixture shares production tables.
		var n int
		if err := f.pool.QueryRowContext(ctx, "SELECT 20").Scan(&n); err != nil || n != 20 {
			return nil, errors.New("fixture unavailable")
		}
	}
	rows := make([]*types.SearchResult, 20)
	for i := range rows {
		rows[i] = &types.SearchResult{
			ID:              strconv.Itoa(i),
			KnowledgeID:     "doc",
			KnowledgeBaseID: id,
			Score:           1 - float64(i)/20,
		}
	}
	Rows(ctx, "materialize", rows)
	return rows, nil
}

func fixedRequest(n int) Request {
	req := Request{Query: "差旅制度", Params: types.SearchParams{MatchCount: 20}}
	for i := range n {
		id := "kb" + strconv.Itoa(i)
		req.Bases = append(req.Bases, &types.KnowledgeBase{ID: id, TenantID: 41})
		req.Targets = append(
			req.Targets,
			&types.SearchTarget{TenantID: 41, KnowledgeBaseID: id, Type: types.SearchTargetTypeKnowledgeBase},
		)
	}
	return req
}

func TestSingleVectorPerGroupAndCancellation(t *testing.T) {
	ctx := types.WithCaller(context.Background(), types.Caller{TenantID: 41})
	t.Setenv("WEKNORA_RETRIEVAL_ENGINE_PROFILES", "agent_tool,quick@41")
	require.True(t, Enabled(ctx, Quick))
	require.False(t, Enabled(types.WithCaller(ctx, types.Caller{TenantID: 42}), Quick))
	require.False(t, Enabled(ctx, MCPTool))
	backend := &fixedSearch{}
	e := Engine{Backend: backend}
	r := fixedRequest(20)
	out := e.Retrieve(ctx, r)
	require.NoError(t, out.Err)
	require.Len(t, out.Hits, 20)
	require.EqualValues(t, 1, backend.calls.Load())
	require.EqualValues(t, 1, backend.embeddings.Load())
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, e.Retrieve(cancelled, r).Err, context.Canceled)
	require.EqualValues(t, 1, backend.calls.Load())
}

// Run explicitly on a dedicated test database. This is a repeatable observer
// microbenchmark, not a production or model-server latency guarantee.
func TestTraceLatencyMatrix(t *testing.T) {
	if os.Getenv("WEKNORA_TRACE_BENCH") != "1" {
		t.Skip("opt-in latency experiment")
	}
	pg := os.Getenv("WEKNORA_REPOSITORY_TEST_POSTGRES_DSN")
	require.NotEmpty(t, pg)
	for _, fixture := range []struct{ driver, dsn string }{
		{"sqlite3", filepath.Join(t.TempDir(), "latency.db")},
		{"pgx", pg},
	} {
		t.Run(fixture.driver, func(t *testing.T) {
			db, err := sql.Open(fixture.driver, fixture.dsn)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			for _, size := range []int{1, 8} {
				db.SetMaxOpenConns(size)
				db.SetMaxIdleConns(size)
				for _, n := range []int{1, 5, 20} {
					for _, workers := range []int{1, 16, 64} {
						name := fmt.Sprintf("pool%d-kb%d-c%d", size, n, workers)
						t.Run(name, func(t *testing.T) { measureTrace(t, db, fixedRequest(n), workers) })
					}
				}
			}
		})
	}
}

func measureTrace(t *testing.T, db *sql.DB, req Request, workers int) {
	ctx := types.WithCaller(t.Context(), types.Caller{TenantID: 41})
	backend := &fixedSearch{pool: db}
	engine := Engine{Backend: backend}
	var failures atomic.Int64
	count := max(80, 4*workers)
	for round := range 3 {
		var p95 [3]int64
		for i := range 3 {
			mode := (i + round) % 3
			durations := make([]int64, count)
			var wg sync.WaitGroup
			for worker := range workers {
				wg.Go(func() {
					for at := worker; at < count; at += workers {
						started := time.Now()
						reqCtx := ctx
						var rec *trace.Recorder
						if mode > 0 {
							reqCtx, rec = trace.Start(ctx, []byte("fixed-test-key"), mode == 2, false)
							reqCtx = trace.Begin(reqCtx, Quick, req.Query)
							ObserveScope(reqCtx, req.Targets, req.Params)
						}
						rows := engine.Retrieve(reqCtx, req)
						if rows.Err != nil || len(rows.Hits) != 20 {
							failures.Add(1)
						}
						if rec != nil {
							if snap, ok := rec.Seal(); !ok || snap.Partial || snap.Truncated {
								failures.Add(1)
							}
						}
						durations[at] = time.Since(started).Microseconds()
					}
				})
			}
			wg.Wait()
			slices.Sort(durations)
			p95[mode] = durations[(count*95+99)/100-1]
		}
		t.Logf("matrix %s round=%d n=%d off=%d summary=%d detail=%d", t.Name(), round+1, count, p95[0], p95[1], p95[2])
	}
	require.Zero(t, failures.Load())
	require.EqualValues(t, count*9, backend.embeddings.Load())
	require.EqualValues(t, count*9, backend.calls.Load())
}
