package rerank

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/api"
	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/stretchr/testify/require"
)

func TestRerankRequiredAdmissionStopsEveryPhysicalBatch(t *testing.T) {
	limiter.SetGovernor(limiter.NewRedisLimiter(nil), 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	provider := &governedRerankProvider{}
	ranker := newWrapped(provider, api.RerankSettings{MaxDocuments: 1, MaxConcurrency: 4})
	_, err := ranker.Rerank(limiter.WithRequiredAdmission(t.Context()), "query", []string{"a", "b", "c", "d"})
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	require.Zero(t, provider.calls.Load())
}
