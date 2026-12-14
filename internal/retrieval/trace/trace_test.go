package trace

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"sync"
	"testing"
)

func TestParallelInvocationsAreBoundedAndPrivate(t *testing.T) {
	ctx, r := Start(context.Background(), []byte("tenant-specific"), true, false)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			c := Begin(ctx, "agent_tool", "private 医疗记录")
			Scope(c, "kb", []string{"secret-name"}, "secret-model-endpoint")
			Record(c, Stage{Kind: "keyword", Threshold: Score(math.Inf(-1))}, 400,
				func(i int) Node { return Node{Out: i + 1, Score: Score(math.NaN())} }, nil)
		})
	}
	wg.Wait()
	s, ok := r.Seal()
	if !ok || !s.Truncated || len(s.Calls) != 8 || s.SingleKB != "" {
		t.Fatalf("not bounded: calls=%d", len(s.Calls))
	}
	raw, err := json.Marshal(s)
	if err != nil || len(raw) > OnlineBytes || strings.Contains(string(raw), "医疗") ||
		strings.Contains(string(raw), "secret") {
		t.Fatalf("trace leaked or invalid: %v", err)
	}
	Mark(ctx, "late", "failed", 1, 0)
	if _, ok := r.Seal(); ok {
		t.Fatal("double seal")
	}
}

func TestScopeCanOnlyNarrow(t *testing.T) {
	ctx, r := Start(context.Background(), nil, false, false)
	c := Begin(ctx, "quick", "q")
	for _, id := range []string{"a", "b", "a"} {
		Scope(c, id, id, 1)
	}
	Record(
		c,
		Stage{Kind: "test", Input: 2, Output: 1},
		2,
		func(int) Node { panic("summary must not build detail") },
		nil,
	)
	s, _ := r.Seal()
	if s.SingleKB != "" || s.Calls[0].Stages[0].Output != 1 {
		t.Fatal("mixed scope")
	}
}
