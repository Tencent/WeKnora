package agent

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestFinalAnswerContext(t *testing.T) {
	engine := &AgentEngine{}

	t.Run("live parent keeps synthesis cancellable", func(t *testing.T) {
		parent, cancel := context.WithCancel(context.Background())
		ctx, stop, ok := engine.finalAnswerContext(parent)
		require.True(t, ok)
		require.NoError(t, ctx.Err())

		cancel()
		require.Eventually(t, func() bool { return ctx.Err() != nil }, time.Second, time.Millisecond)
		stop()
	})

	t.Run("expired deadline detaches for salvage", func(t *testing.T) {
		parent, cancel := context.WithTimeout(context.Background(), time.Millisecond)
		defer cancel()
		<-parent.Done()
		require.ErrorIs(t, parent.Err(), context.DeadlineExceeded)

		ctx, stop, ok := engine.finalAnswerContext(parent)
		require.True(t, ok)
		defer stop()
		require.NoError(t, ctx.Err())
		deadline, hasDeadline := ctx.Deadline()
		require.True(t, hasDeadline)
		require.WithinDuration(t, time.Now().Add(finalAnswerTimeout), deadline, 2*time.Second)
	})

	t.Run("user cancellation refuses synthesis", func(t *testing.T) {
		parent, cancel := context.WithCancel(context.Background())
		cancel()

		ctx, _, ok := engine.finalAnswerContext(parent)
		require.False(t, ok)
		require.Nil(t, ctx)
	})
}
