package service

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestWebSearchTempKBStateSetsSlidingTTLAndExpires(t *testing.T) {
	mini := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })

	svc := NewWebSearchStateService(rdb, nil, nil)
	ctx := context.Background()

	svc.SaveWebSearchTempKBState(
		ctx,
		"sess-ttl",
		"kb-temp-1",
		map[string]bool{"https://example.com": true},
		[]string{"k-1"},
	)

	ttl := mini.TTL("tempkb:sess-ttl")
	if ttl <= 0 || ttl > webSearchTempKBStateTTL {
		t.Fatalf("initial TTL = %v, want (0, %v]", ttl, webSearchTempKBStateTTL)
	}

	// Advance half the TTL, read back, and verify sliding TTL refresh.
	mini.FastForward(webSearchTempKBStateTTL / 2)
	kbID, seen, ids := svc.GetWebSearchTempKBState(ctx, "sess-ttl")
	if kbID != "kb-temp-1" || !seen["https://example.com"] || len(ids) != 1 || ids[0] != "k-1" {
		t.Fatalf("unexpected loaded state: kb=%q seen=%v ids=%v", kbID, seen, ids)
	}
	refreshedTTL := mini.TTL("tempkb:sess-ttl")
	if refreshedTTL <= webSearchTempKBStateTTL/2 {
		t.Fatalf("TTL was not refreshed on read: got %v", refreshedTTL)
	}

	// Advance past TTL without access and confirm key expires cleanly.
	mini.FastForward(webSearchTempKBStateTTL + time.Minute)
	if mini.Exists("tempkb:sess-ttl") {
		t.Fatal("expected tempkb:sess-ttl to expire after TTL")
	}
}
