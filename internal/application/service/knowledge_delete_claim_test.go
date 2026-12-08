package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

// TestShouldDequeueParseTasksIncludesFinalizing locks the delete claim sweep
// predicate to every status that can still own queued parse work. 'finalizing'
// is the enrichment fan-out window: it enqueues the most subtasks, so a delete
// that skipped it left orphan chunks/graph/summary tasks behind. This test pins
// the delete-side contract, which is deliberately wider than
// isInFlightParseStatus: 'deleting' is included because the HTTP handler
// pre-claims the row, so a worker planning afterwards sees 'deleting' while the
// subtasks queued a moment ago are still there.
func TestShouldDequeueParseTasksIncludesFinalizing(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   bool
	}{
		{name: "pending owns queued tasks", status: types.ParseStatusPending, want: true},
		{name: "processing owns running tasks", status: types.ParseStatusProcessing, want: true},
		{name: "finalizing owns fan-out subtasks", status: types.ParseStatusFinalizing, want: true},
		{name: "completed owns nothing", status: types.ParseStatusCompleted, want: false},
		{name: "failed owns nothing", status: types.ParseStatusFailed, want: false},
		{name: "cancelled owns nothing in flight", status: types.ParseStatusCancelled, want: false},
		{name: "deleting still owns subtasks queued before the claim", status: types.ParseStatusDeleting, want: true},
		{name: "empty status owns nothing", status: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, shouldDequeueParseTasks(tc.status))
		})
	}
}
