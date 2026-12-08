package router

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// The cancel sweep pages every queue's pending, scheduled and retry states, and
// does it twice: once to drain, once to catch what entered those states while
// the active cancellation was settling. That cost is what made the cancel API
// time out on a large backlog, and it is the reason the sweep moved off the
// request path. This test measures the cost instead of guessing at it.
//
// It is a measurement, not an assertion about wall-clock time: a threshold would
// fail on a slower machine for reasons that say nothing about the code. It logs
// the elapsed time and the implied per-page cost so the number can be compared
// against the reported backlog. Skipped unless WEKNORA_TEST_REDIS_ADDR is set.
func TestCancelSweepCostOnLargeBacklog(t *testing.T) {
	addr := os.Getenv("WEKNORA_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set WEKNORA_TEST_REDIS_ADDR to measure the cancel sweep")
	}
	const (
		queue   = "default"
		backlog = 50000
	)
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Ping(context.Background()).Err())

	asynqClient := asynq.NewClientFromRedisClient(client)
	t.Cleanup(func() { _ = asynqClient.Close() })
	inspector := asynq.NewInspectorFromRedisClient(client)
	t.Cleanup(func() {
		// Leave the shared instance as we found it.
		_, _ = inspector.DeleteAllPendingTasks(queue)
		_, _ = inspector.DeleteAllScheduledTasks(queue)
		_, _ = inspector.DeleteAllRetryTasks(queue)
	})

	// Seed a backlog shaped like the report: many tasks whose knowledge row is
	// already gone, plus a few for one document that is being cancelled now.
	body := func(knowledgeID string) []byte {
		payload, err := json.Marshal(map[string]string{"knowledge_id": knowledgeID})
		require.NoError(t, err)
		return payload
	}
	// Every seeded task references the document being cancelled, so the sweep
	// must both page the whole backlog and delete every match.
	seedStart := time.Now()
	seeded := asynq.NewTask(types.TypeChunkExtract, body("knowledge-gone"))
	for i := 0; i < backlog; i++ {
		_, err := asynqClient.Enqueue(seeded)
		require.NoError(t, err)
	}
	seedElapsed := time.Since(seedStart)

	sweepStart := time.Now()
	deleted, cancelled, err := (&asynqTaskInspector{inspector: inspector}).
		CancelTasksForKnowledgeIDs(context.Background(), map[string]struct{}{"knowledge-gone": {}})
	sweepElapsed := time.Since(sweepStart)
	require.NoError(t, err)
	require.Equal(t, backlog, deleted, "every seeded task must be removed")
	require.Equal(t, 0, cancelled, "nothing was running")

	// Two passes of ceil(backlog/pageSize) page reads is the floor the code
	// implies; anything far above it means per-task overhead dominates.
	pageSize := 100
	pages := 2 * ((backlog + pageSize - 1) / pageSize)
	t.Logf("backlog=%d seed=%s sweep=%s deleted=%d implied_pages=%d per_page=%s extrapolated_800k=%s",
		backlog, seedElapsed.Round(time.Millisecond), sweepElapsed.Round(time.Millisecond),
		deleted, pages, (sweepElapsed / time.Duration(pages)).Round(time.Microsecond),
		(sweepElapsed * time.Duration(800000/backlog)).Round(time.Second))
	fmt.Printf("MEASURE backlog=%d sweep=%s extrapolated_800k=%s\n",
		backlog, sweepElapsed.Round(time.Millisecond),
		(sweepElapsed * time.Duration(800000/backlog)).Round(time.Second))
}

// The complement: the sweep pages the whole backlog whether or not anything
// matches, so this is the cost a cleanup run pays when the documents it was
// asked about have nothing queued. It is the number that decides whether
// batching the cancelled documents multiplies the work.
func TestCancelSweepCostWhenNothingMatches(t *testing.T) {
	addr := os.Getenv("WEKNORA_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set WEKNORA_TEST_REDIS_ADDR to measure the cancel sweep")
	}
	const (
		queue   = "default"
		backlog = 50000
	)
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Ping(context.Background()).Err())

	asynqClient := asynq.NewClientFromRedisClient(client)
	t.Cleanup(func() { _ = asynqClient.Close() })
	inspector := asynq.NewInspectorFromRedisClient(client)
	t.Cleanup(func() {
		_, _ = inspector.DeleteAllPendingTasks(queue)
		_, _ = inspector.DeleteAllScheduledTasks(queue)
		_, _ = inspector.DeleteAllRetryTasks(queue)
	})

	payload, err := json.Marshal(map[string]string{"knowledge_id": "knowledge-untouched"})
	require.NoError(t, err)
	seeded := asynq.NewTask(types.TypeChunkExtract, payload)
	for i := 0; i < backlog; i++ {
		_, err := asynqClient.Enqueue(seeded)
		require.NoError(t, err)
	}

	sweepStart := time.Now()
	deleted, cancelled, err := (&asynqTaskInspector{inspector: inspector}).
		CancelTasksForKnowledgeIDs(context.Background(), map[string]struct{}{"knowledge-cancelled": {}})
	elapsed := time.Since(sweepStart)

	require.NoError(t, err)
	require.Equal(t, 0, deleted)
	require.Equal(t, 0, cancelled)
	t.Logf("backlog=%d no_match_sweep=%s", backlog, elapsed.Round(time.Millisecond))
	fmt.Printf("MEASURE_NO_MATCH backlog=%d sweep=%s\n", backlog, elapsed.Round(time.Millisecond))
}
