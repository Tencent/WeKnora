package vlm

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/models/limiter"
	"github.com/stretchr/testify/require"
)

func TestVLMRequiredAdmissionStopsProvider(t *testing.T) {
	limiter.SetGovernor(limiter.NewRedisLimiter(nil), 1)
	t.Cleanup(func() { limiter.SetGovernor(nil, 0) })
	calls := 0
	w := &concurrencyVLM{inner: budgetProbeVLM{call: func(context.Context) { calls++ }}}
	_, err := w.Predict(limiter.WithRequiredAdmission(t.Context()), nil, "data")
	require.ErrorIs(t, err, limiter.ErrAdmissionUnavailable)
	require.Zero(t, calls)
}
