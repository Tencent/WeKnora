package stream

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func TestNewStreamManagerAutoSelectsRedisWhenRedisAddrConfigured(t *testing.T) {
	mini := miniredis.RunT(t)
	t.Setenv("STREAM_MANAGER_TYPE", "")
	t.Setenv("REDIS_ADDR", mini.Addr())
	t.Setenv("REDIS_USERNAME", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "0")
	t.Setenv("REDIS_PREFIX", "auto-stream")

	mgr, err := NewStreamManager()
	if err != nil {
		t.Fatalf("NewStreamManager() error: %v", err)
	}
	redisMgr, ok := mgr.(*RedisStreamManager)
	if !ok {
		t.Fatalf("expected *RedisStreamManager when REDIS_ADDR is set, got %T", mgr)
	}

	ctx := context.Background()
	err = redisMgr.AppendEvent(ctx, "sess-1", "msg-1", interfaces.StreamEvent{
		Type:    types.ResponseTypeAnswer,
		Content: "hello",
	})
	if err != nil {
		t.Fatalf("AppendEvent: %v", err)
	}
	events, next, err := redisMgr.GetEvents(ctx, "sess-1", "msg-1", 0)
	if err != nil {
		t.Fatalf("GetEvents: %v", err)
	}
	if len(events) != 1 || next != 1 || events[0].Content != "hello" {
		t.Fatalf("unexpected events=%+v next=%d", events, next)
	}

	// Closing an owned manager must close its private Redis client.
	if err := redisMgr.Close(); err != nil {
		t.Fatalf("Close(): %v", err)
	}
	if err := redisMgr.AppendEvent(ctx, "sess-1", "msg-1", interfaces.StreamEvent{
		Type:    types.ResponseTypeAnswer,
		Content: "after-close",
	}); err == nil {
		t.Fatal("expected AppendEvent to fail after closing owned RedisStreamManager")
	}
}

func TestNewStreamManagerWithRedisReusesSharedClientWithoutClosingIt(t *testing.T) {
	mini := miniredis.RunT(t)
	shared := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = shared.Close() })

	t.Setenv("STREAM_MANAGER_TYPE", "")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_PREFIX", "shared-stream")

	mgr, err := NewStreamManagerWithRedis(shared)
	if err != nil {
		t.Fatalf("NewStreamManagerWithRedis() error: %v", err)
	}
	redisMgr, ok := mgr.(*RedisStreamManager)
	if !ok {
		t.Fatalf("expected *RedisStreamManager, got %T", mgr)
	}

	ctx := context.Background()
	if err := redisMgr.AppendEvent(ctx, "sess-shared", "msg-shared", interfaces.StreamEvent{
		Type:    types.ResponseTypeAnswer,
		Content: "shared-ok",
	}); err != nil {
		t.Fatalf("AppendEvent on shared manager: %v", err)
	}
	events, _, err := redisMgr.GetEvents(ctx, "sess-shared", "msg-shared", 0)
	if err != nil || len(events) != 1 || events[0].Content != "shared-ok" {
		t.Fatalf("GetEvents on shared manager: events=%+v err=%v", events, err)
	}

	if err := redisMgr.Close(); err != nil {
		t.Fatalf("Close() returned unexpected error: %v", err)
	}
	// Shared Redis client must stay open after stream manager closes.
	if err := shared.Ping(ctx).Err(); err != nil {
		t.Fatalf("shared redis client was closed unexpectedly: %v", err)
	}
}

func TestNewStreamManagerHonorsExplicitMemoryOverride(t *testing.T) {
	mini := miniredis.RunT(t)
	shared := redis.NewClient(&redis.Options{Addr: mini.Addr()})
	t.Cleanup(func() { _ = shared.Close() })

	t.Setenv("STREAM_MANAGER_TYPE", TypeMemory)
	t.Setenv("REDIS_ADDR", mini.Addr())

	mgr, err := NewStreamManagerWithRedis(shared)
	if err != nil {
		t.Fatalf("NewStreamManagerWithRedis() error: %v", err)
	}
	if _, ok := mgr.(*MemoryStreamManager); !ok {
		t.Fatalf("expected *MemoryStreamManager for explicit memory override, got %T", mgr)
	}
}

func TestNewStreamManagerFallsBackToMemoryWithoutRedis(t *testing.T) {
	t.Setenv("STREAM_MANAGER_TYPE", "")
	t.Setenv("REDIS_ADDR", "")

	mgr, err := NewStreamManagerWithRedis(nil)
	if err != nil {
		t.Fatalf("NewStreamManagerWithRedis(nil) error: %v", err)
	}
	if _, ok := mgr.(*MemoryStreamManager); !ok {
		t.Fatalf("expected *MemoryStreamManager without Redis, got %T", mgr)
	}
}

func TestNewStreamManagerExplicitRedisErrorsOnUnreachableAddr(t *testing.T) {
	t.Setenv("STREAM_MANAGER_TYPE", TypeRedis)
	t.Setenv("REDIS_ADDR", "127.0.0.1:1")
	t.Setenv("REDIS_DB", "0")

	done := make(chan error, 1)
	go func() {
		_, err := NewStreamManager()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected connection error for unreachable Redis, got nil")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("NewStreamManager timed out on unreachable Redis")
	}
}

func TestNewStreamManagerSelectsRedisWhenSentinelConfigured(t *testing.T) {
	t.Setenv("STREAM_MANAGER_TYPE", "")
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_SENTINEL_ADDRS", "sentinel:26379")
	t.Setenv("REDIS_MASTER_NAME", "")

	_, err := NewStreamManager()
	if err == nil {
		t.Fatal("expected invalid Sentinel configuration to fail instead of falling back to memory")
	}
}
