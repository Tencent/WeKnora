package types

import (
	"context"
	"sync"
	"testing"
)

// TestFirstSeenInScopeWithoutScopeCountsEveryCall pins the no-scope default:
// a direct HybridSearch call must keep counting exactly as it did before the
// scope existed, or every existing single-target caller silently changes.
func TestFirstSeenInScopeWithoutScopeCountsEveryCall(t *testing.T) {
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if !FirstSeenInScope(ctx, "k1") {
			t.Fatalf("call %d: without a scope every retrieval must count", i+1)
		}
	}
}

// TestFirstSeenInScopeCountsOnce is the fan-out case the scope exists for: the
// same document returned by two targets yields one request.
func TestFirstSeenInScopeCountsOnce(t *testing.T) {
	ctx := WithRetrievalScope(context.Background())
	if !FirstSeenInScope(ctx, "k1") {
		t.Fatal("first sighting must count")
	}
	if FirstSeenInScope(ctx, "k1") {
		t.Fatal("second sighting in the same scope must not count")
	}
	if !FirstSeenInScope(ctx, "k2") {
		t.Fatal("a different document must still count")
	}
}

// TestWithRetrievalScopeReplacesRatherThanNests: a handler that re-enters its
// own fan-out opens a new scope, so the next question counts again.
func TestWithRetrievalScopeReplacesRatherThanNests(t *testing.T) {
	ctx := WithRetrievalScope(context.Background())
	if !FirstSeenInScope(ctx, "k1") {
		t.Fatal("first scope: k1 must count")
	}
	next := WithRetrievalScope(ctx)
	if !FirstSeenInScope(next, "k1") {
		t.Fatal("a fresh scope must count k1 again")
	}
	if FirstSeenInScope(ctx, "k1") {
		t.Fatal("the outer scope must still remember k1")
	}
}

// TestFirstSeenInScopeConcurrent runs the check the way concurrentSearchByTargets
// does — many goroutines sharing one context — so `go test -race` proves the
// scope is safe for the fan-out it was written for.
func TestFirstSeenInScopeConcurrent(t *testing.T) {
	ctx := WithRetrievalScope(context.Background())
	const workers, ids = 16, 8

	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		first = make(map[string]int, ids)
	)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < ids; i++ {
				id := string(rune('a' + i))
				if FirstSeenInScope(ctx, id) {
					mu.Lock()
					first[id]++
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()

	if len(first) != ids {
		t.Fatalf("expected %d distinct documents to count, got %d", ids, len(first))
	}
	for id, n := range first {
		if n != 1 {
			t.Fatalf("document %q counted %d times, want exactly 1", id, n)
		}
	}
}

// TestFirstSeenInScopeNeverMergesEmptyIDs: an empty knowledge id means "unknown
// document". Counting two of them as one would silently drop results, so an
// empty id must always pass and must never occupy the scope.
func TestFirstSeenInScopeNeverMergesEmptyIDs(t *testing.T) {
	ctx := WithRetrievalScope(context.Background())
	for i := 0; i < 3; i++ {
		if !FirstSeenInScope(ctx, "") {
			t.Fatalf("call %d: an empty knowledge id must never be deduped", i+1)
		}
	}
	// The empty id must not have poisoned a real document either.
	if !FirstSeenInScope(ctx, "k1") {
		t.Fatal("a real document must still count after empty ids were seen")
	}
}
