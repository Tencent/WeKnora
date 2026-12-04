package rerank

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

type governedRerankProvider struct{ active, peak, calls atomic.Int32 }

func (p *governedRerankProvider) Rerank(ctx context.Context, _ string, docs []string) ([]api.RerankResult, error) {
	p.calls.Add(1)
	active := p.active.Add(1)
	defer p.active.Add(-1)
	for peak := p.peak.Load(); active > peak; peak = p.peak.Load() {
		if p.peak.CompareAndSwap(peak, active) {
			break
		}
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Millisecond):
	}
	return []api.RerankResult{{Index: 0, Score: .5, Text: docs[0]}}, nil
}

func TestRerankBackgroundBatchesShareModelGovernor(t *testing.T) {
	installRerankTestGovernor(t)
	provider := &governedRerankProvider{}
	ctx := types.WithBackgroundTask(t.Context())
	var wg sync.WaitGroup
	errors := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			ranker := newWrapped(provider, api.RerankSettings{MaxDocuments: 1, MaxConcurrency: 4})
			result, err := ranker.Rerank(ctx, "query", []string{"a", "b", "c", "d", "e", "f"})
			if err == nil && len(result) != 6 {
				err = fmt.Errorf("rerank returned %d results, expected six", len(result))
			}
			errors <- err
		})
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		require.NoError(t, err)
	}
	require.EqualValues(t, 12, provider.calls.Load())
	require.EqualValues(t, 1, provider.peak.Load(), "the governor must count each physical batch across operations")
}

func TestRerankCanceledBeforeAdmissionDoesNotCallProvider(t *testing.T) {
	installRerankTestGovernor(t)
	provider := &governedRerankProvider{}
	ranker := newWrapped(provider, api.RerankSettings{MaxDocuments: 1})
	ctx, cancel := context.WithCancel(types.WithBackgroundTask(t.Context()))
	cancel()
	_, err := ranker.Rerank(ctx, "query", []string{"a", "b"})
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, provider.calls.Load(), "canceled work must not start another provider request")
}

func installRerankTestGovernor(t *testing.T) {
	t.Helper()
	governor := limiter.NewLocalLimiter()
	if addr := os.Getenv("MODEL_GOVERNOR_REDIS_ADDR"); addr != "" {
		require.True(t, strings.HasPrefix(addr, "127.0.0.1:"), "isolated loopback Redis required")
		client := redis.NewClient(&redis.Options{Addr: addr, DB: 15})
		require.NoError(t, client.Ping(t.Context()).Err())
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		governor = limiter.NewRedisLimiter(client)
	} else {
		require.NotEqual(t, "1", os.Getenv("REQUIRE_MODEL_GOVERNOR_REDIS"), "required Redis fixture missing")
	}
	limiter.SetGovernor(governor, 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
}
