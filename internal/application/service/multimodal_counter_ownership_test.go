package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Run against the same Lua operations used in production and the Lite mutex
// implementation. A late image may not drain or delete a replacement batch.
func TestMultimodalCounterOwnershipAcrossReplacement(t *testing.T) {
	for _, mode := range []string{"lite", "redis"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			var client *redis.Client
			if mode == "redis" {
				server := miniredis.RunT(t)
				client = redis.NewClient(&redis.Options{Addr: server.Addr()})
				t.Cleanup(func() { _ = client.Close() })
			}
			key := "ownership-replacement-" + mode
			t.Cleanup(func() { liteMultimodalDel(key) })
			require.NoError(t, seedMultimodalCounter(ctx, client, key, "old", 1))
			require.NoError(t, seedMultimodalCounter(ctx, client, key, "new", 2))
			for _, oldBatch := range []string{"old", ""} {
				_, current, err := decrementMultimodalCounter(ctx, client, key, oldBatch, 1)
				require.NoError(t, err)
				require.False(t, current)
				deleteMultimodalCounter(ctx, client, key, oldBatch)
			}
			pending, current, err := decrementMultimodalCounter(ctx, client, key, "new", 1)
			require.NoError(t, err)
			require.True(t, current)
			require.Equal(t, int64(1), pending)
			deleteMultimodalCounter(ctx, client, key, "new")
			_, current, err = decrementMultimodalCounter(ctx, client, key, "new", 1)
			require.NoError(t, err)
			require.False(t, current, "a completed batch cannot recreate its counter")
			pending, current, err = decrementMultimodalCounter(ctx, client, key, "", 1)
			require.NoError(t, err)
			require.True(t, current, "legacy tasks retain their missing-counter fallback")
			require.Equal(t, int64(-1), pending)
			deleteMultimodalCounter(ctx, client, key, "")
		})
	}
}
