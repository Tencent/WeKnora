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

// Scheduled per-knowledge tasks report the earliest due instant per knowledge;
// pending tasks (backlog) and non-knowledge task types are excluded.
func TestScheduledKnowledgeWorkReportsDueInstants(t *testing.T) {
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
	// Two scheduled tasks for one knowledge: the earliest instant wins.
	scheduleAt(types.TypeQuestionGeneration, `{"knowledge_id":"k-sched"}`, "later", due.Add(10*time.Minute))
	scheduleAt(types.TypeChunkExtract, `{"knowledge_id":"k-sched"}`, "earlier", due)
	scheduleAt(types.TypeSummaryGeneration, `{"knowledge_id":"k-other"}`, "other", due.Add(5*time.Minute))
	// Pending (not scheduled) backlog task must not appear.
	enqueueTask(t, asynqClient, types.TypeImageMultimodal, `{"knowledge_id":"k-pending"}`, "pending")
	// Non-knowledge task type is excluded even when scheduled.
	scheduleAt(types.TypeWikiIngest, `{"knowledge_base_id":"kb-1"}`, "wiki", due)

	work, err := inspector.ScheduledKnowledgeWork(context.Background())
	if err != nil {
		t.Fatalf("ScheduledKnowledgeWork: %v", err)
	}
	if len(work) != 2 {
		t.Fatalf("got %d entries, want 2: %v", len(work), work)
	}
	if got := work["k-sched"]; !got.Equal(due) {
		t.Fatalf("k-sched due = %s, want %s", got, due)
	}
	if got := work["k-other"]; !got.Equal(due.Add(5 * time.Minute)) {
		t.Fatalf("k-other due = %s, want %s", got, due.Add(5*time.Minute))
	}
	if _, ok := work["k-pending"]; ok {
		t.Fatal("pending backlog task must not be reported as scheduled work")
	}
}

// A Redis failure is an error, not an empty schedule.
func TestScheduledKnowledgeWorkReportsBackendErrors(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = redisClient.Close() })
	inspector := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(redisClient), redis: redisClient}
	server.Close()

	if _, err := inspector.ScheduledKnowledgeWork(context.Background()); err == nil {
		t.Fatal("expected an error when Redis is down")
	}
}
