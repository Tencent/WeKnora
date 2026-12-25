package router

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// Scheduled tasks are grouped by knowledge (per-knowledge tasks) and by
// knowledge base (wiki tasks); pending tasks (backlog) are excluded.
func TestScheduledWorkGroupsByKnowledgeAndKnowledgeBase(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})
	inspector := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(redisClient), redis: redisClient}

	due := time.Now().Add(time.Hour).Truncate(time.Second)
	scheduleAt := func(taskType, payload, taskID string, at time.Time) {
		if _, err := asynqClient.Enqueue(
			asynq.NewTask(taskType, []byte(payload)),
			asynq.Queue(types.QueueDefault),
			asynq.TaskID(taskID),
			asynq.ProcessAt(at),
		); err != nil {
			t.Fatalf("schedule %s: %v", taskID, err)
		}
	}
	// Two scheduled tasks for one knowledge keep both distinct due instants.
	scheduleAt(types.TypeQuestionGeneration, `{"knowledge_id":"k-sched"}`, "later", due.Add(10*time.Minute))
	scheduleAt(types.TypeChunkExtract, `{"knowledge_id":"k-sched"}`, "earlier", due)
	scheduleAt(types.TypeSummaryGeneration, `{"knowledge_id":"k-other"}`, "other", due.Add(5*time.Minute))
	// Pending (not scheduled) backlog task must not appear.
	enqueueTask(t, asynqClient, types.TypeImageMultimodal, `{"knowledge_id":"k-pending"}`, "pending")
	// KB-scoped wiki triggers are reported per knowledge base, not per knowledge.
	scheduleAt(types.TypeWikiIngest, `{"knowledge_base_id":"kb-1"}`, "wiki", due)

	work, err := inspector.ScheduledWork(context.Background())
	if err != nil {
		t.Fatalf("ScheduledWork: %v", err)
	}
	if len(work.Knowledge) != 2 {
		t.Fatalf("got %d knowledge entries, want 2: %v", len(work.Knowledge), work.Knowledge)
	}
	if !work.KnowledgeDueAt("k-sched", due) || !work.KnowledgeDueAt("k-sched", due.Add(10*time.Minute)) {
		t.Fatalf("k-sched due instants = %v, want %s and %s", work.Knowledge["k-sched"], due, due.Add(10*time.Minute))
	}
	if len(work.Knowledge["k-sched"]) != 2 {
		t.Fatalf("k-sched should keep one entry per distinct instant, got %v", work.Knowledge["k-sched"])
	}
	if !work.KnowledgeDueAt("k-other", due.Add(5*time.Minute)) {
		t.Fatalf("k-other due instants = %v, want %s", work.Knowledge["k-other"], due.Add(5*time.Minute))
	}
	if _, ok := work.Knowledge["k-pending"]; ok {
		t.Fatal("pending backlog task must not be reported as scheduled work")
	}
	if got := work.KnowledgeBases["kb-1"]; len(got) != 1 || !got[0].Equal(due) {
		t.Fatalf("kb-1 wiki due instants = %v, want [%s]", got, due)
	}
}

// A Redis failure is an error, not an empty schedule.
func TestScheduledWorkReportsBackendErrors(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })
	inspector := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(redisClient), redis: redisClient}
	server.Close()

	if _, err := inspector.ScheduledWork(context.Background()); err == nil {
		t.Fatal("expected an error when Redis is down")
	}
}

func TestRunAllScheduledTasksOnlyMovesRequestedQueues(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})
	inspector := &asynqTaskInspector{
		inspector: asynq.NewInspectorFromRedisClient(redisClient),
		redis:     redisClient,
	}
	due := time.Now().Add(time.Hour).Truncate(time.Second)
	for _, tc := range []struct {
		queue, id, taskType string
	}{
		{types.QueueGraph, "graph-1", types.TypeChunkExtract},
		{types.QueueGraph, "graph-2", types.TypeSummaryGeneration},
		{types.QueueSummary, "summary-1", types.TypeSummaryGeneration},
	} {
		if _, err := asynqClient.Enqueue(
			asynq.NewTask(tc.taskType, []byte(`{}`)),
			asynq.Queue(tc.queue), asynq.TaskID(tc.id), asynq.ProcessAt(due),
		); err != nil {
			t.Fatalf("schedule %s: %v", tc.id, err)
		}
	}

	moved, err := inspector.RunAllScheduledTasks(context.Background(), []string{"", types.QueueGraph})
	if err != nil {
		t.Fatalf("RunAllScheduledTasks: %v", err)
	}
	if moved != 2 {
		t.Fatalf("moved = %d, want 2", moved)
	}
	graphScheduled, err := inspector.inspector.ListScheduledTasks(types.QueueGraph)
	if err != nil || len(graphScheduled) != 0 {
		t.Fatalf("graph scheduled = %d, err=%v; want 0", len(graphScheduled), err)
	}
	graphPending, err := inspector.inspector.ListPendingTasks(types.QueueGraph)
	if err != nil || len(graphPending) != 2 {
		t.Fatalf("graph pending = %d, err=%v; want 2", len(graphPending), err)
	}
	summaryScheduled, err := inspector.inspector.ListScheduledTasks(types.QueueSummary)
	if err != nil || len(summaryScheduled) != 1 {
		t.Fatalf("summary scheduled = %d, err=%v; want 1", len(summaryScheduled), err)
	}
}
