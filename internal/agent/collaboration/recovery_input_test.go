package collaboration

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRestartWakeKeepsIndependentTriggersWhenSteerReadFails(t *testing.T) {
	for _, tc := range []struct {
		name       string
		waitEnded  bool
		childEvent bool
		wantWake   int32
	}{
		{name: "child result", childEvent: true, wantWake: 1},
		{name: "wait timeout", waitEnded: true, wantWake: 1},
		{name: "still waiting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store, scope := testStore(t)
			runtime := New(store, nil)
			parent, err := runtime.AcquireParent(ctx, scope)
			require.NoError(t, err)
			now := time.Now()
			until := now.Add(time.Hour)
			if tc.waitEnded {
				until = now.Add(-time.Second)
			}
			require.NoError(t, parent.SaveWait(ctx, []byte("checkpoint"), until))
			require.NoError(t, store.Change(ctx, scope, func(g *Group) error {
				g.ParentLease = now.Add(-time.Second)
				if tc.childEvent {
					g.NextSequence++
					g.Events = append(g.Events, Event{Sequence: g.NextSequence, Kind: "succeeded"})
				}
				return nil
			}))

			runtime.ParentInput = func(context.Context, Scope, string) (bool, error) {
				return false, errors.New("steering read temporarily unavailable")
			}
			var wakes atomic.Int32
			runtime.WakeParent = func(ctx context.Context, b *Binding, _ []byte) error {
				wakes.Add(1)
				return b.ClearWait(ctx)
			}
			runtime.Tick(ctx)
			runtime.workers.Wait()
			require.Equal(t, tc.wantWake, wakes.Load())
			if tc.wantWake == 0 {
				require.NotNil(t, read(t, store, scope).ParentWait)
			} else {
				require.Nil(t, read(t, store, scope).ParentWait)
			}
		})
	}
}
