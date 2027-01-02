package compaction

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func backgroundFixture(t *testing.T) (context.Context, []chat.Message) {
	ctx := context.WithValue(t.Context(), types.TenantIDContextKey, uint64(1))
	ctx = context.WithValue(ctx, types.UserIDContextKey, "owner")
	ctx = types.WithModelAgent(ctx, &types.CustomAgent{ID: "agent"})
	msgs := withStoredHistory(reactTurn(0), storedTurn("old", 0, ""))
	msgs[2].Content = filler(5200)
	return ctx, msgs
}

func TestBackgroundCompactionTriggerAndIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, msgs := backgroundFixture(t)
		var store Background
		llm := &stubChat{response: "summary"}
		c := New(llm, newEstimator(t), testSettings())
		require.Nil(t, store.Begin(t.Context(), c, "s"))
		turn := store.Begin(ctx, c, "s")
		turn.MaybePrepare(ctx, msgs, 20799) // just below 65% of 32k
		synctest.Wait()
		require.Zero(t, llm.calls)
		turn.MaybePrepare(ctx, msgs, 20800)
		turn.MaybePrepare(ctx, msgs, 30000)
		synctest.Wait()
		require.Equal(t, 1, llm.calls)
		turn.Finish(true)

		for _, other := range []context.Context{
			context.WithValue(ctx, types.TenantIDContextKey, uint64(2)),
			context.WithValue(ctx, types.SessionTenantIDContextKey, uint64(2)),
			context.WithValue(ctx, types.UserIDContextKey, "another"),
			types.WithPrincipal(ctx, types.Principal{Type: types.PrincipalIMUser, ID: "another"}),
			types.WithCaller(ctx, types.Caller{TenantID: 2, UserID: "owner"}),
			types.WithEmbedVisitorID(ctx, "other"),
			types.WithTenantAPIKeyScope(ctx, types.TenantAPIKeyScope{KeyID: 1}),
			types.WithModelAgent(ctx, &types.CustomAgent{ID: "other"}),
		} {
			require.Nil(t, store.Begin(other, c, "s").job)
		}
		require.Nil(t, store.Begin(ctx, c, "other").job)
		// A new instruction and later messages belong to the live request.
		msgs[0].Content = "updated system"
		msgs = append(msgs, chat.Message{Role: "user", Content: "new steer"})
		next := store.Begin(ctx, c, "s")
		next.MaybePrepare(ctx, msgs, 31000)
		result := next.Take(ctx, msgs, ReasonThreshold)
		require.NotNil(t, result)
		require.Equal(t, msgs[0], result.Messages[0])
		require.Equal(t, msgs[3:], result.Messages[2:])
		require.Nil(t, store.Begin(ctx, c, "s").Take(ctx, msgs, ReasonThreshold))
		require.Equal(t, 1, llm.calls)
	})
}

type differentModel struct{ stubChat }

func (*differentModel) GetModelID() string { return "different" }

func TestBackgroundCompactionDiscardsUnusableSummary(t *testing.T) {
	scenarios := []string{
		"edit", "turn", "kind", "signature", "orphan", "model", "budget", "tail", "overflow", "stop", "expiry",
	}
	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, msgs := backgroundFixture(t)
				var store Background
				c := New(&stubChat{response: "previous"}, newEstimator(t), testSettings())
				turn := store.Begin(ctx, c, "s")
				turn.MaybePrepare(ctx, msgs, 22000)
				synctest.Wait()
				store.mu.Lock()
				ready := turn.job.ready != nil
				store.mu.Unlock()
				require.True(t, ready)
				turn.Finish(scenario != "stop")
				reason := ReasonThreshold
				switch scenario {
				case "edit":
					msgs[1].Content = "edited"
				case "turn":
					msgs[1].TurnID = "replaced"
				case "kind":
					msgs[1].Kind = chat.MessageKindCompactionSummary
				case "signature":
					msgs[2].ReplayModelKey = "different"
				case "orphan":
					msgs[3].Role = "tool"
				case "model":
					c = New(&differentModel{}, newEstimator(t), testSettings())
				case "budget":
					c.settings.KeepRecentTokens++
				case "tail":
					msgs[3].Content = filler(12000)
				case "overflow":
					reason = ReasonOverflow
				case "expiry":
					time.Sleep(summaryTTL + time.Second) // virtual time
					synctest.Wait()
				}
				require.Nil(t, store.Begin(ctx, c, "s").Take(ctx, msgs, reason))
				require.Empty(t, store.jobs)
			})
		})
	}
}

func TestBackgroundCompactionWithinLiveToolLoop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, _ := backgroundFixture(t)
		msgs := reactTurn(60)
		var store Background
		llm := &stubChat{response: "working on the deck"}
		c := New(llm, newEstimator(t), testSettings())
		prep := Prepare(msgs, c.settings, c.estimator)
		require.True(t, prep.IsSplitTurn)
		turn := store.Begin(ctx, c, "s")
		turn.MaybePrepare(ctx, msgs, 22000)
		// Simulate the foreground rewriting a nested argument while sending a request.
		call := &msgs[2].ToolCalls[0]
		original := call.Function.Arguments
		call.Function.Arguments = "{}"
		synctest.Wait()
		call.Function.Arguments = original
		msgs = append(msgs, chat.Message{
			Role: "user", Content: "change direction",
		})
		result := turn.Take(ctx, msgs, ReasonThreshold)
		require.NotNil(t, result)
		require.True(t, result.SplitTurn)
		require.Nil(t, result.Checkpoint)
		require.Equal(t, msgs[prep.FirstKeptIdx:], result.Messages[2:])
		require.Equal(t, result.Messages[2].ToolCalls[0].ID, result.Messages[3].ToolCallID)
	})
}

func TestBackgroundCompactionInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, msgs := backgroundFixture(t)
		var store Background
		llm := &pacedChat{chunks: answerChunks(1), gap: time.Second}
		c := New(llm, newEstimator(t), testSettings())
		request, cancel := context.WithCancel(ctx)
		defer cancel()
		turn := store.Begin(request, c, "0")
		turn.MaybePrepare(request, msgs, 22000)
		turn.Finish(true)
		synctest.Wait()
		cancel()
		time.Sleep(4 * time.Second)
		synctest.Wait()
		require.NotNil(t, store.Begin(ctx, c, "0").Take(ctx, msgs, ReasonThreshold),
			"a successful turn can finish preparing after its request closes")

		request, cancel = context.WithCancel(ctx)
		for i := range maxPreparing + 1 {
			turn := store.Begin(request, c, fmt.Sprint(i))
			turn.MaybePrepare(request, msgs, 22000)
		}
		synctest.Wait()
		require.EqualValues(t, 1+maxPreparing, llm.opened.Load())
		cancel()
		synctest.Wait()
		require.Zero(t, store.running)
		require.Empty(t, store.jobs)

		// An active stream can beat every stall timeout but must still yield
		// its slot at the overall preparation deadline.
		llm.chunks, llm.gap = answerChunks(10), time.Minute
		slow := store.Begin(ctx, c, "slow")
		slow.MaybePrepare(ctx, msgs, 22000)
		slow.Finish(true)
		synctest.Wait()
		require.EqualValues(t, 2+maxPreparing, llm.opened.Load())
		time.Sleep(prepareLimit + time.Second)
		synctest.Wait()
		require.Zero(t, store.running)
		require.Empty(t, store.jobs)
	})
}

type panickingChat struct{ stubChat }

func (*panickingChat) ChatStream(
	context.Context, []chat.Message, *chat.ChatOptions,
) (<-chan types.StreamResponse, error) {
	panic("model stream failed to open")
}

func TestBackgroundCompactionReleasesSlotAfterProviderPanic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, msgs := backgroundFixture(t)
		var store Background
		c := New(&panickingChat{}, newEstimator(t), testSettings())
		turn := store.Begin(ctx, c, "s")
		turn.MaybePrepare(ctx, msgs, 22000)
		synctest.Wait()
		require.Zero(t, store.running)
		require.Empty(t, store.jobs)
	})
}

func TestBackgroundCompactionSkipsSmallHistoryAndFailedSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, msgs := backgroundFixture(t)
		var store Background
		llm := &stubChat{err: errors.New("busy")}
		c := New(llm, newEstimator(t), testSettings())
		small := withStoredHistory(reactTurn(0), storedTurn("small", 0, ""))
		small[3].Content = filler(5200) // only the newest message is large
		short := store.Begin(ctx, c, "s")
		short.MaybePrepare(ctx, small, 22000)
		synctest.Wait()
		short.Finish(true)
		require.Zero(t, llm.calls)
		turn := store.Begin(ctx, c, "s")
		turn.MaybePrepare(ctx, msgs, 22000)
		synctest.Wait()
		turn.MaybePrepare(ctx, msgs, 24000)
		synctest.Wait()
		require.Equal(t, 1, llm.calls)
		require.Nil(t, turn.Take(ctx, msgs, ReasonThreshold))
		result, err := c.Compact(ctx, msgs, ReasonThreshold)
		require.NoError(t, err)
		require.True(t, result.Degraded)
		require.Equal(t, 1+maxSummarizationAttempts, llm.calls)
	})
}
