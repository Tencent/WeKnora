package stream

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/redis/go-redis/v9"
)

// 流管理器类型
const (
	TypeMemory = "memory"
	TypeRedis  = "redis"

	// defaultStreamTTL bounds stream and live-run keys in Redis. Live-run keys
	// are refreshed while the turn is still streaming (AppendEvent / GetEvents /
	// steer writes), so a run longer than this TTL does not look idle to /steer.
	defaultStreamTTL = time.Hour
)

// NewStreamManager creates a StreamManager from environment variables.
// When STREAM_MANAGER_TYPE is unset, Redis is automatically selected whenever
// REDIS_ADDR is configured so multi-replica deployments do not silently fall
// back to process-local memory streams.
func NewStreamManager() (interfaces.StreamManager, error) {
	return NewStreamManagerWithRedis(nil)
}

// NewStreamManagerWithRedis creates a StreamManager, reusing the shared
// redisClient when Redis mode is active. An explicit STREAM_MANAGER_TYPE=memory
// always selects the in-memory manager (e.g. Lite / single-process tests).
func NewStreamManagerWithRedis(redisClient *redis.Client) (interfaces.StreamManager, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("STREAM_MANAGER_TYPE")))
	redisAddr := strings.TrimSpace(os.Getenv("REDIS_ADDR"))

	switch mode {
	case TypeMemory:
		return NewMemoryStreamManager(), nil
	case TypeRedis:
		return newRedisStreamManager(redisClient, redisAddr)
	case "":
		if redisClient != nil || redisAddr != "" {
			return newRedisStreamManager(redisClient, redisAddr)
		}
		return NewMemoryStreamManager(), nil
	default:
		logger.Warnf(
			context.Background(),
			"[StreamManager] unknown STREAM_MANAGER_TYPE=%q; falling back to memory",
			mode,
		)
		return NewMemoryStreamManager(), nil
	}
}

func newRedisStreamManager(redisClient *redis.Client, redisAddr string) (interfaces.StreamManager, error) {
	prefix := os.Getenv("REDIS_PREFIX")
	if redisClient != nil {
		return NewRedisStreamManagerWithClient(redisClient, prefix, defaultStreamTTL)
	}
	db, err := strconv.Atoi(os.Getenv("REDIS_DB"))
	if err != nil {
		db = 0
	}
	return NewRedisStreamManager(
		redisAddr,
		os.Getenv("REDIS_USERNAME"),
		os.Getenv("REDIS_PASSWORD"),
		db,
		prefix,
		defaultStreamTTL,
	)
}
