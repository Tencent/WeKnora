package router

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
)

// A batch delete must discard queued work for its own documents in one pass and
// leave every other document alone — including work of task types that are not
// cancelable per knowledge.
func TestCancelTasksForKnowledgeIDsScopesToTargetIDs(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})
	inspector := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(redisClient), redis: redisClient}

	enqueueTask(t, asynqClient, types.TypeChunkExtract, `{"knowledge_id":"k-1"}`, "chunk-1")
	enqueueTask(t, asynqClient, types.TypeSummaryGeneration, `{"knowledge_id":"k-1"}`, "summary-1")
	enqueueTask(t, asynqClient, types.TypeQuestionGeneration, `{"knowledge_id":"k-2"}`, "question-2")
	scheduleTask(t, asynqClient, types.TypeKnowledgePostProcess, `{"knowledge_id":"k-2"}`, "post-2")
	enqueueTask(t, asynqClient, types.TypeChunkExtract, `{"knowledge_id":"k-3"}`, "chunk-3")
	// Not cancelable per knowledge: a KB-level task must survive even when its
	// payload happens to name a target document.
	enqueueTask(t, asynqClient, types.TypeKBClone, `{"knowledge_id":"k-1"}`, "clone-1")

	deleted, _, err := inspector.CancelTasksForKnowledgeIDs(
		context.Background(), map[string]struct{}{"k-1": {}, "k-2": {}},
	)
	if err != nil {
		t.Fatalf("CancelTasksForKnowledgeIDs: %v", err)
	}
	if deleted != 4 {
		t.Fatalf("deleted %d tasks, want 4 (two for k-1, two for k-2)", deleted)
	}

	remaining, err := inspector.QueuedKnowledgeIDs(context.Background())
	if err != nil {
		t.Fatalf("QueuedKnowledgeIDs: %v", err)
	}
	if _, ok := remaining["k-1"]; ok {
		t.Fatal("k-1 still has queued work")
	}
	if _, ok := remaining["k-2"]; ok {
		t.Fatal("k-2 still has queued work")
	}
	if _, ok := remaining["k-3"]; !ok {
		t.Fatal("an unrelated document lost its queued work")
	}
}

// An empty target set must not scan or remove anything.
func TestCancelTasksForKnowledgeIDsEmptySetIsNoOp(t *testing.T) {
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})
	inspector := &asynqTaskInspector{inspector: asynq.NewInspectorFromRedisClient(redisClient), redis: redisClient}
	enqueueTask(t, asynqClient, types.TypeChunkExtract, `{"knowledge_id":"k-1"}`, "chunk-1")

	deleted, cancelled, err := inspector.CancelTasksForKnowledgeIDs(context.Background(), nil)
	if err != nil {
		t.Fatalf("CancelTasksForKnowledgeIDs: %v", err)
	}
	if deleted != 0 || cancelled != 0 {
		t.Fatalf("deleted=%d cancelled=%d, want zero for an empty set", deleted, cancelled)
	}
	if _, err := inspector.HasQueuedTasksForKnowledge(context.Background(), "k-1"); err != nil {
		t.Fatalf("HasQueuedTasksForKnowledge: %v", err)
	}
}
