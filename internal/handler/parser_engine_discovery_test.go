package handler

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/stretchr/testify/require"
)

type parserDiscoveryReader struct {
	interfaces.DocumentReader
	list func(context.Context, map[string]string) ([]types.ParserEngineInfo, error)
}

func (*parserDiscoveryReader) IsConnected() bool { return true }

func (r *parserDiscoveryReader) ListEngines(
	ctx context.Context, overrides map[string]string,
) ([]types.ParserEngineInfo, error) {
	return r.list(ctx, overrides)
}

func TestFetchRemoteEnginesBoundsDiscoveryWithoutDroppingResults(t *testing.T) {
	reader := &parserDiscoveryReader{
		list: func(ctx context.Context, overrides map[string]string) ([]types.ParserEngineInfo, error) {
			deadline, ok := ctx.Deadline()
			require.True(t, ok, "a stalled DocReader must not hold discovery open indefinitely")
			require.Positive(t, time.Until(deadline))
			require.LessOrEqual(t, time.Until(deadline), 5*time.Second)
			require.Equal(t, map[string]string{"odl_hybrid": "off"}, overrides)
			return []types.ParserEngineInfo{{Name: "builtin", Available: true}}, nil
		},
	}
	got := (&SystemHandler{}).fetchRemoteEngines(context.Background(), reader, map[string]string{"odl_hybrid": "off"})
	require.Equal(t, []types.ParserEngineInfo{{Name: "builtin", Available: true}}, got)
}

func TestFetchRemoteEnginesPreservesShorterCallerDeadline(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	parent, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	reader := &parserDiscoveryReader{
		list: func(ctx context.Context, _ map[string]string) ([]types.ParserEngineInfo, error) {
			got, ok := ctx.Deadline()
			require.True(t, ok)
			require.Equal(t, deadline, got)
			return nil, context.DeadlineExceeded
		},
	}
	require.Nil(t, (&SystemHandler{}).fetchRemoteEngines(parent, reader, nil))
}
