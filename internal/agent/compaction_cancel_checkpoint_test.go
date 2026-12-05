package agent

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/agent/compaction"
	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

type canceledCheckpointChat struct {
	summarizerChat
	cancel   context.CancelFunc
	cancelAt int
	opened   int
}

func (m *canceledCheckpointChat) ChatStream(
	ctx context.Context, messages []chat.Message, options *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	m.opened++
	if m.opened != m.cancelAt {
		return m.summarizerChat.ChatStream(ctx, messages, options)
	}
	m.cancel()
	stream := make(chan types.StreamResponse)
	close(stream)
	return stream, nil
}

func TestContextCompactionCanceledTurnNeverReachesCheckpointSink(t *testing.T) {
	for _, cancelAt := range []int{0, 1, 2} {
		t.Run([]string{"before", "history", "prefix"}[cancelAt], func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			model := &canceledCheckpointChat{cancel: cancel, cancelAt: cancelAt}
			engine := newTestEngine(t, model, withMaxContextTokens(40000), withMaxCompletionTokens(4000))
			sink := &recordingCheckpointSink{}
			engine.SetContextCheckpointSink(sink)
			if cancelAt == 0 {
				cancel()
			}
			messages := storedHistoryOverflow()
			actual, changed := engine.runCompaction(ctx, messages, 1, compaction.ReasonThreshold)
			require.False(t, changed)
			require.Equal(t, messages, actual)
			require.Empty(t, sink.saved, "even a sink that ignores context must not receive a canceled compaction")
			require.Equal(t, cancelAt, model.opened, "cancellation cannot launch a second summary or retry")
		})
	}
}
