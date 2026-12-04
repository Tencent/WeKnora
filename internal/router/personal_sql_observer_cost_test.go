package router

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestControlledSQLDriverStackSamplingPreservesCounts(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		captures int
	}{
		{"first", 1}, {"none", 0}, {"legacy_each", 100},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			counts := &controlledDriverSQLCounts{stackMode: tc.mode}
			for i := 0; i < 100; i++ {
				ctx := counts.TraceQueryStart(context.Background(), nil,
					pgx.TraceQueryStartData{SQL: "SELECT id FROM users WHERE id=$1"})
				end := pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")}
				counts.TraceQueryEnd(ctx, nil, end)
			}
			got := counts.snapshot()
			if got.StackCaptures != tc.captures || got.Categories["other"].Calls != 100 ||
				got.Categories["other"].ServerCommandCompletions != 100 ||
				got.InFlight != 0 || got.InvalidEnd != 0 {
				t.Fatal("observer sampling changed actual call or acknowledgment accounting")
			}
		})
	}
}

func BenchmarkControlledSQLDriverStackModes(b *testing.B) {
	for _, mode := range []string{"legacy_each", "first", "none"} {
		b.Run(mode, func(b *testing.B) {
			counts := &controlledDriverSQLCounts{stackMode: mode}
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				ctx := counts.TraceQueryStart(context.Background(), nil,
					pgx.TraceQueryStartData{SQL: "SELECT id FROM users WHERE id=$1"})
				end := pgx.TraceQueryEndData{CommandTag: pgconn.NewCommandTag("SELECT 1")}
				counts.TraceQueryEnd(ctx, nil, end)
			}
		})
	}
}
