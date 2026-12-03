package embedding

import (
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/stretchr/testify/require"
)

func TestEmbeddingRequiredAdmissionStopsSingleBatchAndPool(t *testing.T) {
	limiter.SetGovernor(limiter.NewRedisLimiter(nil), 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	provider := newFakeEmbedder("required-embedding")
	close(provider.release)
	w := &concurrencyEmbedder{inner: provider}
	ctx := limiter.WithRequiredAdmission(t.Context())
	_, err := w.Embed(ctx, "data")
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	_, err = w.BatchEmbed(ctx, []string{"data"})
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	_, err = w.BatchEmbedWithPool(ctx, w, []string{"data"})
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	require.Empty(t, provider.enter, "no physical embedding request may bypass failed admission")

	// Exercise the actual ants pool and factory/decorator chain as well as the
	// minimal wrapper above. Child batch contexts must retain the policy.
	t.Setenv("BATCH_EMBED_SIZE", "1")
	var requests atomic.Int32
	pooled := newPooledEmbedder(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1]}]}`))
	})
	_, err = pooled.BatchEmbedWithPool(ctx, pooled, []string{"a", "b", "c"})
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	require.Zero(t, requests.Load(), "real pooled HTTP calls must also stop before transmission")
}
