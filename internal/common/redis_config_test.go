package common

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
)

func resetRedisConfigEnv(t *testing.T) {
	t.Helper()
	t.Setenv(envRedisAddr, "")
	t.Setenv(envRedisUsername, "")
	t.Setenv(envRedisPassword, "")
	t.Setenv(envRedisDB, "")
	t.Setenv(envRedisSentinelAddrs, "")
	t.Setenv(envRedisMasterName, "")
	t.Setenv(envRedisSentinelUsername, "")
	t.Setenv(envRedisSentinelPassword, "")
	resetRedisTLSEnv(t)
}

func TestParseRedisSentinelConfig(t *testing.T) {
	t.Run("disabled when unset", func(t *testing.T) {
		resetRedisConfigEnv(t)

		cfg, err := ParseRedisSentinelConfig()
		if err != nil {
			t.Fatalf("ParseRedisSentinelConfig() error: %v", err)
		}
		if cfg.Enabled() {
			t.Fatal("expected Sentinel to be disabled")
		}
	})

	t.Run("parses trimmed deduplicated addresses", func(t *testing.T) {
		resetRedisConfigEnv(t)
		t.Setenv(envRedisSentinelAddrs, " sentinel-1:26379, sentinel-2:26379, sentinel-1:26379, ")
		t.Setenv(envRedisMasterName, " mymaster ")
		t.Setenv(envRedisSentinelUsername, "sentinel-user")
		t.Setenv(envRedisSentinelPassword, "sentinel-pass")

		cfg, err := ParseRedisSentinelConfig()
		if err != nil {
			t.Fatalf("ParseRedisSentinelConfig() error: %v", err)
		}
		if !cfg.Enabled() {
			t.Fatal("expected Sentinel to be enabled")
		}
		if cfg.MasterName != "mymaster" {
			t.Fatalf("MasterName = %q, want mymaster", cfg.MasterName)
		}
		if len(cfg.SentinelAddrs) != 2 || cfg.SentinelAddrs[0] != "sentinel-1:26379" ||
			cfg.SentinelAddrs[1] != "sentinel-2:26379" {
			t.Fatalf("SentinelAddrs = %#v", cfg.SentinelAddrs)
		}
		if cfg.SentinelUsername != "sentinel-user" || cfg.SentinelPassword != "sentinel-pass" {
			t.Fatal("expected Sentinel credentials to be parsed")
		}
	})

	t.Run("rejects partial configuration", func(t *testing.T) {
		resetRedisConfigEnv(t)
		t.Setenv(envRedisSentinelAddrs, "sentinel-1:26379")
		if _, err := ParseRedisSentinelConfig(); err == nil {
			t.Fatal("expected error when only REDIS_SENTINEL_ADDRS is set")
		}

		resetRedisConfigEnv(t)
		t.Setenv(envRedisMasterName, "mymaster")
		if _, err := ParseRedisSentinelConfig(); err == nil {
			t.Fatal("expected error when only REDIS_MASTER_NAME is set")
		}
	})
}

func TestRedisConfigured(t *testing.T) {
	resetRedisConfigEnv(t)
	if RedisConfigured() {
		t.Fatal("expected Redis to be disabled")
	}

	t.Setenv(envRedisAddr, "redis:6379")
	if !RedisConfigured() {
		t.Fatal("expected Redis to be configured from REDIS_ADDR")
	}

	resetRedisConfigEnv(t)
	t.Setenv(envRedisSentinelAddrs, "sentinel:26379")
	t.Setenv(envRedisMasterName, "mymaster")
	if !RedisConfigured() {
		t.Fatal("expected Redis to be configured from Sentinel")
	}
}

func TestRedisDB(t *testing.T) {
	resetRedisConfigEnv(t)
	t.Setenv(envRedisDB, "3")
	if got := RedisDB(); got != 3 {
		t.Fatalf("RedisDB() = %d, want 3", got)
	}

	t.Setenv(envRedisDB, "not-a-number")
	if got := RedisDB(); got != 0 {
		t.Fatalf("RedisDB() with invalid value = %d, want 0", got)
	}
}

func TestNewRedisClientDirect(t *testing.T) {
	resetRedisConfigEnv(t)
	mini := miniredis.RunT(t)

	client, err := NewRedisClient(mini.Addr(), "", "", 0)
	if err != nil {
		t.Fatalf("NewRedisClient() error: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	if got := client.Options().Addr; got != mini.Addr() {
		t.Fatalf("Options().Addr = %q, want %q", got, mini.Addr())
	}
	if err := client.Ping(context.Background()).Err(); err != nil {
		t.Fatalf("Ping() error: %v", err)
	}
}

func TestNewRedisClientSentinel(t *testing.T) {
	resetRedisConfigEnv(t)
	master := miniredis.RunT(t)
	sentinelAddr := startFakeRedisSentinel(t, "mymaster", master.Addr())

	t.Setenv(envRedisAddr, "ignored-direct:6379")
	t.Setenv(envRedisSentinelAddrs, sentinelAddr)
	t.Setenv(envRedisMasterName, "mymaster")

	client, err := NewRedisClient("ignored-direct:6379", "", "", 0)
	if err != nil {
		t.Fatalf("NewRedisClient() error: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })

	ctx := context.Background()
	if err := client.Ping(ctx).Err(); err != nil {
		t.Fatalf("Ping() through Sentinel error: %v", err)
	}
	if err := client.Set(ctx, "sentinel-key", "sentinel-value", 0).Err(); err != nil {
		t.Fatalf("Set() through Sentinel error: %v", err)
	}
	if got, err := client.Get(ctx, "sentinel-key").Result(); err != nil || got != "sentinel-value" {
		t.Fatalf("Get() through Sentinel = %q, %v", got, err)
	}
}

func startFakeRedisSentinel(t *testing.T, masterName, masterAddr string) string {
	t.Helper()
	host, port, err := net.SplitHostPort(masterAddr)
	if err != nil {
		t.Fatalf("split master address: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen fake sentinel: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveFakeRedisSentinel(conn, masterName, host, port)
		}
	}()

	return ln.Addr().String()
}

func serveFakeRedisSentinel(conn net.Conn, masterName, masterHost, masterPort string) {
	defer func() { _ = conn.Close() }()
	reader := bufio.NewReader(conn)

	for {
		args, err := readRESPCommand(reader)
		if err != nil {
			return
		}
		if len(args) == 0 {
			continue
		}

		switch strings.ToLower(args[0]) {
		case "ping":
			_, _ = io.WriteString(conn, "+PONG\r\n")
		case "hello":
			_, _ = io.WriteString(conn,
				"%2\r\n$6\r\nserver\r\n$5\r\nredis\r\n$7\r\nversion\r\n$5\r\n7.0.0\r\n")
		case "sentinel":
			if len(args) >= 3 && strings.EqualFold(args[1], "get-master-addr-by-name") &&
				args[2] == masterName {
				_, _ = fmt.Fprintf(conn, "*2\r\n$%d\r\n%s\r\n$%d\r\n%s\r\n",
					len(masterHost), masterHost, len(masterPort), masterPort)
			} else {
				_, _ = io.WriteString(conn, "*0\r\n")
			}
		default:
			_, _ = io.WriteString(conn, "+OK\r\n")
		}
	}
}

func readRESPCommand(reader *bufio.Reader) ([]string, error) {
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimRight(line, "\r\n")
	if !strings.HasPrefix(line, "*") {
		return strings.Fields(line), nil
	}

	count, err := strconv.Atoi(strings.TrimPrefix(line, "*"))
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, count)
	for i := 0; i < count; i++ {
		header, err := reader.ReadString('\n')
		if err != nil {
			return nil, err
		}
		header = strings.TrimRight(header, "\r\n")
		if !strings.HasPrefix(header, "$") {
			return nil, fmt.Errorf("unexpected RESP header %q", header)
		}
		length, err := strconv.Atoi(strings.TrimPrefix(header, "$"))
		if err != nil {
			return nil, err
		}
		buf := make([]byte, length+2)
		if _, err := io.ReadFull(reader, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:length]))
	}
	return args, nil
}
