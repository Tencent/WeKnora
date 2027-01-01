package router

import (
	"testing"

	"github.com/hibiken/asynq"
)

func resetAsynqRedisEnv(t *testing.T) {
	t.Helper()
	t.Setenv("REDIS_ADDR", "")
	t.Setenv("REDIS_USERNAME", "")
	t.Setenv("REDIS_PASSWORD", "")
	t.Setenv("REDIS_DB", "")
	t.Setenv("REDIS_SENTINEL_ADDRS", "")
	t.Setenv("REDIS_MASTER_NAME", "")
	t.Setenv("REDIS_SENTINEL_USERNAME", "")
	t.Setenv("REDIS_SENTINEL_PASSWORD", "")
}

func TestGetAsynqRedisClientOptDirect(t *testing.T) {
	resetAsynqRedisEnv(t)
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("REDIS_DB", "2")

	opt, err := getAsynqRedisClientOpt()
	if err != nil {
		t.Fatalf("getAsynqRedisClientOpt() error: %v", err)
	}
	direct, ok := opt.(*asynq.RedisClientOpt)
	if !ok {
		t.Fatalf("expected *asynq.RedisClientOpt, got %T", opt)
	}
	if direct.Addr != "redis:6379" || direct.DB != 2 {
		t.Fatalf("unexpected direct option: %+v", direct)
	}
}

func TestGetAsynqRedisClientOptSentinel(t *testing.T) {
	resetAsynqRedisEnv(t)
	t.Setenv("REDIS_ADDR", "redis:6379")
	t.Setenv("REDIS_DB", "2")
	t.Setenv("REDIS_SENTINEL_ADDRS", "sentinel-1:26379, sentinel-2:26379")
	t.Setenv("REDIS_MASTER_NAME", "mymaster")
	t.Setenv("REDIS_SENTINEL_USERNAME", "sentinel-user")
	t.Setenv("REDIS_SENTINEL_PASSWORD", "sentinel-pass")

	opt, err := getAsynqRedisClientOpt()
	if err != nil {
		t.Fatalf("getAsynqRedisClientOpt() error: %v", err)
	}
	failover, ok := opt.(*asynq.RedisFailoverClientOpt)
	if !ok {
		t.Fatalf("expected *asynq.RedisFailoverClientOpt, got %T", opt)
	}
	if failover.MasterName != "mymaster" || failover.DB != 2 {
		t.Fatalf("unexpected failover option: %+v", failover)
	}
	if len(failover.SentinelAddrs) != 2 || failover.SentinelAddrs[0] != "sentinel-1:26379" {
		t.Fatalf("unexpected SentinelAddrs: %#v", failover.SentinelAddrs)
	}
	if failover.SentinelUsername != "sentinel-user" || failover.SentinelPassword != "sentinel-pass" {
		t.Fatal("expected Sentinel credentials to be populated")
	}
}

func TestGetAsynqRedisClientOptRejectsPartialSentinel(t *testing.T) {
	resetAsynqRedisEnv(t)
	t.Setenv("REDIS_SENTINEL_ADDRS", "sentinel-1:26379")

	if _, err := getAsynqRedisClientOpt(); err == nil {
		t.Fatal("expected error for partial Sentinel configuration")
	}
}
