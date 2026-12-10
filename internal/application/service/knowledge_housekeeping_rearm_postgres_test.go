package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/testutil/syncdb"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestHousekeepingWikiRearmPostgresRedis(t *testing.T) {
	addr := os.Getenv("WIKI_HOUSEKEEPING_REDIS_ADDR")
	if addr == "" {
		if os.Getenv("REQUIRE_WIKI_HOUSEKEEPING_INTEGRATION") == "1" {
			t.Fatal("real Redis address required")
		}
		t.Skip("requires disposable PostgreSQL and Redis")
	}
	db := syncdb.Open(t, "postgres")
	for _, ddl := range []string{knowledgeTestDDL, housekeepingSpansDDL, housekeepingPendingOpsDDL} {
		ddl = strings.ReplaceAll(ddl, "INTEGER PRIMARY KEY AUTOINCREMENT", "BIGSERIAL PRIMARY KEY")
		ddl = strings.ReplaceAll(ddl, "DATETIME", "TIMESTAMPTZ")
		ddl = strings.ReplaceAll(ddl, "payload     TEXT", "payload     JSONB")
		require.NoError(t, db.Exec(ddl).Error)
	}
	ctx := context.Background()
	rc := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rc.Close() })
	require.NoError(t, rc.Ping(ctx).Err())
	queue := asynq.NewClientFromRedisClient(rc)
	inspector := asynq.NewInspectorFromRedisClient(rc)
	svc := newHousekeepingSvcForTest(db)
	svc.task = queue
	kb := "housekeeping-" + strings.ReplaceAll(t.Name(), "/", "-")
	stale := time.Now().Add(-72 * time.Hour)
	for _, id := range []string{"fresh-retry", "parked", "expired"} {
		require.NoError(t, db.Exec(`INSERT INTO knowledges
 (id,tenant_id,knowledge_base_id,parse_status,summary_status,pending_subtasks_count,updated_at)
 VALUES (?,7,?,'finalizing','completed',1,?)`, id, kb, stale).Error)
		payload, err := json.Marshal(WikiPendingOp{Op: WikiOpIngest, KnowledgeID: id, Attempt: 1})
		require.NoError(t, err)
		scope := wikiTaskScope
		if id == "parked" {
			scope = "wiki_skipped_ops"
		}
		require.NoError(t, db.Create(&types.TaskPendingOp{
			TenantID: 7, Scope: scope,
			ScopeID: kb, TaskType: wikiTaskType, Op: WikiOpIngest, DedupKey: id,
			Payload: payload, FailCount: 2, EnqueuedAt: stale,
		}).Error)
		if id == "fresh-retry" {
			require.NoError(t, db.Create(&types.KnowledgeProcessingSpan{
				KnowledgeID: id, Attempt: 1, SpanID: "retry", Name: "postprocess.wiki",
				Kind: types.SpanKindStage, Status: types.SpanStatusRunning, UpdatedAt: time.Now(),
			}).Error)
		}
	}
	t.Setenv("KNOWHUB_WIKI_DOCUMENT_SELECTION", "true")
	var before []types.TaskPendingOp
	require.NoError(t, db.Order("id").Find(&before).Error)
	svc.runSweep(ctx)
	svc.runSweep(ctx)
	tasks, err := inspector.ListScheduledTasks(types.QueueWiki)
	require.NoError(t, err)
	var matching []*asynq.TaskInfo
	for _, info := range tasks {
		var p WikiIngestPayload
		if json.Unmarshal(info.Payload, &p) == nil && p.KnowledgeBaseID == kb {
			matching = append(matching, info)
		}
	}
	require.Len(t, matching, 1, "one real Redis trigger per KB, even with fresh retry spans")
	t.Cleanup(func() { _ = inspector.DeleteTask(types.QueueWiki, matching[0].ID) })
	var after []types.TaskPendingOp
	require.NoError(t, db.Order("id").Find(&after).Error)
	require.Equal(t, before, after, "source operations, claims, payloads and retry counts remain exact")
	for _, id := range []string{"fresh-retry", "parked", "expired"} {
		var k types.Knowledge
		require.NoError(t, db.First(&k, "id=?", id).Error)
		require.Equal(t, types.ParseStatusFinalizing, k.ParseStatus)
		require.Equal(t, 1, k.PendingSubtasksCount)
		if id == "expired" {
			require.Contains(t, k.ErrorMessage, "retained for reviewed recovery")
		}
	}
	// A failed durable probe cannot establish that Wiki work is absent.
	require.NoError(t, db.Exec("ALTER TABLE task_pending_ops RENAME TO retained_pending_ops").Error)
	svc.runSweep(ctx)
	var count int64
	require.NoError(t, db.Table("retained_pending_ops").Count(&count).Error)
	require.EqualValues(t, 3, count)
}
