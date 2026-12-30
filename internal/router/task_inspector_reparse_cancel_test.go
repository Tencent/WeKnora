package router

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Cancelling a document's parse must also remove queued knowledge:list_reparse
// batches that still cover it — the reparse handler has no cancelled-status
// gate, so a surviving batch would re-parse the document and silently
// override the cancellation. Batch deletes must survive: cancelling a parse
// never cancels pending deletions.
func TestCancelTasksForKnowledgeRemovesListReparseBatches(t *testing.T) {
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

	enqueueTask(t, asynqClient, types.TypeDocumentProcess, `{"knowledge_id":"doc"}`, "doc-pending")
	enqueueTask(t, asynqClient, types.TypeKnowledgeListReparse,
		`{"knowledge_base_id":"kb","knowledge_ids":["other","doc"]}`, "reparse-covers-doc")
	scheduleTask(t, asynqClient, types.TypeKnowledgeListReparse,
		`{"knowledge_base_id":"kb","knowledge_ids":["doc","doc-2"]}`, "reparse-scheduled")
	enqueueTask(t, asynqClient, types.TypeKnowledgeListReparse,
		`{"knowledge_base_id":"kb","knowledge_ids":["unrelated"]}`, "reparse-unrelated")
	enqueueTask(t, asynqClient, types.TypeKnowledgeListDelete,
		`{"knowledge_ids":["doc"]}`, "delete-list-covers-doc")

	deleted, cancelled, err := inspector.CancelTasksForKnowledge(context.Background(), "doc")
	require.NoError(t, err)
	require.Equal(t, 3, deleted, "document task plus both covering reparse batches")
	require.Zero(t, cancelled)

	pending, err := inspector.inspector.ListPendingTasks(
		types.QueueDefault, asynq.PageSize(listPageSize), asynq.Page(1),
	)
	require.NoError(t, err)
	require.Len(t, pending, 2)
	require.True(t, hasTaskID(pending, "reparse-unrelated"))
	require.True(t, hasTaskID(pending, "delete-list-covers-doc"))

	scheduled, err := inspector.inspector.ListScheduledTasks(
		types.QueueDefault, asynq.PageSize(listPageSize), asynq.Page(1),
	)
	require.NoError(t, err)
	require.Empty(t, scheduled)
}

func TestMatchesKnowledgeListReparse(t *testing.T) {
	const payload = `{"knowledge_base_id":"kb-1","tenant_id":7,"knowledge_ids":["kid-a","kid-b"]}`
	cases := []struct {
		name     string
		taskType string
		payload  string
		kid      string
		want     bool
	}{
		{"covered id", types.TypeKnowledgeListReparse, payload, "kid-a", true},
		{"last id", types.TypeKnowledgeListReparse, payload, "kid-b", true},
		{"uncovered id", types.TypeKnowledgeListReparse, payload, "kid-c", false},
		{"other task type", types.TypeDocumentProcess, payload, "kid-a", false},
		{"bad json", types.TypeKnowledgeListReparse, "{", "kid-a", false},
		{"empty list", types.TypeKnowledgeListReparse, `{"knowledge_ids":[]}`, "kid-a", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, matchesKnowledgeListReparse(tc.taskType, []byte(tc.payload), tc.kid))
		})
	}
}
