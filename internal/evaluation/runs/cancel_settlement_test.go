package runs

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// Cancellation can commit between the last successful call and task settlement.
// Its result remains useful, but that late success must not undo administrator control.
func TestEvaluationRunsCancelWinsBeforeSettlement(t *testing.T) {
	for _, pg := range []bool{false, true} {
		dialect := "sqlite"
		if pg {
			dialect = "postgres"
		}
		t.Run(dialect, func(t *testing.T) {
			for _, cancelBeforeResponse := range []bool{false, true} {
				name := "after_response"
				if cancelBeforeResponse {
					name = "before_response"
				}
				t.Run(name, func(t *testing.T) {
					s, _ := fixture(t, pg)
					ctx := context.Background()
					run, err := s.Create(ctx, 1, "cancel-settlement-key", map[string]string{"dataset": "v1"}, 1, 2)
					require.NoError(t, err)
					run, err = s.Claim(ctx, 1, run.ID)
					require.NoError(t, err)
					corpus, _, err := s.Begin(ctx, 1, run.ID, run.Owner, -1, `{}`)
					require.NoError(t, err)
					require.NoError(t, s.Complete(ctx, corpus, `{"indexed":true}`, nil))
					question, cached, err := s.Begin(ctx, 1, run.ID, run.Owner, 0, `{"question":"retained"}`)
					require.NoError(t, err)
					require.False(t, cached)
					if cancelBeforeResponse {
						require.NoError(t, s.Control(ctx, 1, run.ID, "cancel"))
					}
					require.NoError(t, s.Complete(ctx, question, `{"answer":"original"}`, nil))
					if !cancelBeforeResponse {
						require.NoError(t, s.Control(ctx, 1, run.ID, "cancel"))
					}
					require.NoError(t, s.Finish(ctx, 1, run.ID, run.Owner, true))
					stored, err := s.Get(ctx, 1, run.ID)
					require.NoError(t, err)
					require.Equal(
						t,
						"canceled",
						stored.State,
						"successful last response must not overwrite committed cancellation",
					)
					require.Equal(t, "cancel", stored.Control)
					require.Equal(t, "canceled", stored.ErrorCode)
					require.Equal(t, 1, stored.Finished)
					require.Equal(t, 2, stored.StepsStarted)
					require.Empty(t, stored.Owner)
					require.Nil(t, stored.LeaseUntil)
					items, err := s.Items(ctx, 1, run.ID)
					require.NoError(t, err)
					require.Len(t, items, 2)
					require.Equal(t, question.InvocationID, items[1].InvocationID)
					require.Equal(t, "completed", items[1].State)
					require.JSONEq(t, `{"answer":"original"}`, items[1].OutcomeJSON)
					require.NoError(t, s.Complete(ctx, question, `{"answer":"original"}`, nil))
					require.ErrorIs(t, s.Control(ctx, 1, run.ID, "resume"), ErrConflict)
					_, _, err = s.Begin(ctx, 1, run.ID, run.Owner, 0, `{"question":"retained"}`)
					require.ErrorIs(t, err, ErrFence)
				})
			}
		})
	}
}
