package common

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

const (
	envRedisAddr             = "REDIS_ADDR"
	envRedisUsername         = "REDIS_USERNAME"
	envRedisPassword         = "REDIS_PASSWORD"
	envRedisDB               = "REDIS_DB"
	envRedisSentinelAddrs    = "REDIS_SENTINEL_ADDRS"
	envRedisMasterName       = "REDIS_MASTER_NAME"
	envRedisSentinelUsername = "REDIS_SENTINEL_USERNAME"
	envRedisSentinelPassword = "REDIS_SENTINEL_PASSWORD"
)

// RedisSentinelConfig holds Redis Sentinel connection settings.
type RedisSentinelConfig struct {
	MasterName       string
	SentinelAddrs    []string
	SentinelUsername string
	SentinelPassword string
}

// Enabled reports whether all required Sentinel settings are present.
func (c RedisSentinelConfig) Enabled() bool {
	return c.MasterName != "" && len(c.SentinelAddrs) > 0
}

// ParseRedisSentinelConfig reads Redis Sentinel settings from the environment.
// It returns an error when Sentinel is only partially configured so an
// operator typo does not silently fall back to a direct Redis connection.
func ParseRedisSentinelConfig() (RedisSentinelConfig, error) {
	cfg := RedisSentinelConfig{
		MasterName:       strings.TrimSpace(os.Getenv(envRedisMasterName)),
		SentinelAddrs:    splitCommaSeparated(os.Getenv(envRedisSentinelAddrs)),
		SentinelUsername: os.Getenv(envRedisSentinelUsername),
		SentinelPassword: os.Getenv(envRedisSentinelPassword),
	}

	if cfg.MasterName == "" && len(cfg.SentinelAddrs) == 0 {
		return RedisSentinelConfig{}, nil
	}
	if cfg.MasterName == "" {
		return RedisSentinelConfig{}, fmt.Errorf(
			"%s is set but %s is empty; both are required for Redis Sentinel",
			envRedisSentinelAddrs, envRedisMasterName,
		)
	}
	if len(cfg.SentinelAddrs) == 0 {
		return RedisSentinelConfig{}, fmt.Errorf(
			"%s is set but %s is empty; both are required for Redis Sentinel",
			envRedisMasterName, envRedisSentinelAddrs,
		)
	}
	return cfg, nil
}

// RedisSentinelConfigured reports whether any Sentinel environment variable is
// set. Used to distinguish "partially configured" from "not configured".
func RedisSentinelConfigured() bool {
	return strings.TrimSpace(os.Getenv(envRedisSentinelAddrs)) != "" ||
		strings.TrimSpace(os.Getenv(envRedisMasterName)) != ""
}

// RedisConfigured reports whether WeKnora should use Redis instead of Lite mode.
func RedisConfigured() bool {
	return strings.TrimSpace(os.Getenv(envRedisAddr)) != "" || RedisSentinelConfigured()
}

// RedisDB returns the configured Redis database index, defaulting to zero.
func RedisDB() int {
	db, err := strconv.Atoi(strings.TrimSpace(os.Getenv(envRedisDB)))
	if err != nil {
		return 0
	}
	return db
}

// NewRedisClient builds a go-redis client from an explicit direct-connect
// address and credentials, or from REDIS_SENTINEL_ADDRS / REDIS_MASTER_NAME
// when Sentinel is configured. Sentinel takes precedence over redisAddr.
func NewRedisClient(redisAddr, redisUsername, redisPassword string, redisDB int) (*redis.Client, error) {
	sentinel, err := ParseRedisSentinelConfig()
	if err != nil {
		return nil, err
	}
	if sentinel.Enabled() {
		return redis.NewFailoverClient(&redis.FailoverOptions{
			MasterName:       sentinel.MasterName,
			SentinelAddrs:    sentinel.SentinelAddrs,
			SentinelUsername: sentinel.SentinelUsername,
			SentinelPassword: sentinel.SentinelPassword,
			Username:         redisUsername,
			Password:         redisPassword,
			DB:               redisDB,
			TLSConfig:        RedisTLSConfig(),
		}), nil
	}

	redisAddr = strings.TrimSpace(redisAddr)
	if redisAddr == "" {
		return nil, fmt.Errorf("%s is empty and Redis Sentinel is not configured", envRedisAddr)
	}
	return redis.NewClient(&redis.Options{
		Addr:      redisAddr,
		Username:  redisUsername,
		Password:  redisPassword,
		DB:        redisDB,
		TLSConfig: RedisTLSConfig(),
	}), nil
}

func splitCommaSeparated(raw string) []string {
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		addr := strings.TrimSpace(part)
		if addr == "" {
			continue
		}
		if _, ok := seen[addr]; ok {
			continue
		}
		seen[addr] = struct{}{}
		result = append(result, addr)
	}
	return result
}
