package compaction

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type cancelOnSummaryChat struct {
	closedStreamChat
	cancel   context.CancelFunc
	cancelAt int
	opened   int
}

func TestCompactionExpiredContextDoesNotOpenStream(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancel()
	model := &cancelOnSummaryChat{cancel: cancel}
	c := New(model, newEstimator(t), testSettings())
	_, _, err := c.streamSummary(ctx, nil, &chat.ChatOptions{})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Zero(t, model.opened)
	result, err := c.Compact(ctx, reactTurn(12), ReasonThreshold)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Nil(t, result)
	require.Zero(t, model.opened)
}

func (c *cancelOnSummaryChat) ChatStream(
	ctx context.Context, messages []chat.Message, opts *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	c.opened++
	if c.opened != c.cancelAt {
		return streamOf(&types.ChatResponse{Content: "## Goal\nsummary", FinishReason: "stop"}), nil
	}
	c.cancel()
	return c.closedStreamChat.ChatStream(ctx, messages, opts)
}

func TestCompactCancellationDoesNotCreateCheckpoint(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cancelAt int
	}{
		{name: "before compaction", cancelAt: 0},
		{name: "while summarizing history", cancelAt: 1},
		{name: "while summarizing the live turn prefix", cancelAt: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.cancelAt == 0 {
				cancel()
			}
			model := &cancelOnSummaryChat{cancel: cancel, cancelAt: tc.cancelAt}
			c := New(model, newEstimator(t), testSettings())
			messages := withStoredHistory(reactTurn(12), storedTurn("turn-a", 1, "/workspace/a.txt"))

			result, err := c.Compact(ctx, messages, ReasonThreshold)
			require.ErrorIs(t, err, context.Canceled)
			require.Nil(t, result)
			assert.Equal(t, tc.cancelAt, model.opened)
		})
	}
}
