package embedding

import (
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
}
