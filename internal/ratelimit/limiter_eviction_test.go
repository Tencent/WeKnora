package ratelimit

import (
	"sync"
	"testing"
	"time"
)

func TestLocalLimiterDeletedWaiterDoesNotEvictReplacementEntry(t *testing.T) {
	for range 32 {
		l := newLocalLimiter()
		stale := &localEntry{}
		stale.mu.Lock()
		l.entries.Store("embed:key", stale)

		ready := make(chan struct{})
		var waiterAllowed bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			close(ready)
			waiterAllowed = l.allow("embed:key", time.Hour, 1)
		}()

		<-ready
		time.Sleep(2 * time.Millisecond)

		stale.deleted = true
		l.entries.CompareAndDelete("embed:key", stale)

		if !l.allow("embed:key", time.Hour, 1) {
			stale.mu.Unlock()
			wg.Wait()
			t.Fatal("replacement request should be allowed on empty key")
		}

		stale.mu.Unlock()
		wg.Wait()

		if waiterAllowed {
			t.Fatal("woken waiter evicted the live replacement entry and bypassed max=1")
		}
		if l.allow("embed:key", time.Hour, 1) {
			t.Fatal("subsequent request within window should still be rate-limited")
		}
	}
}
