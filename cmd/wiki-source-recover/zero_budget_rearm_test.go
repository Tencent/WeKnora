package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func testZeroBudgetArchiveRearm(t *testing.T, db *gorm.DB, audit *repository.WikiRecoveryAudit, source *sourcePreview) {
	t.Helper()
	addr := os.Getenv("WIKI_CHECKPOINT_REDIS_ADDR")
	if addr == "" {
		t.Skip("requires isolated Redis")
	}
	require.True(t, strings.HasPrefix(addr, "127.0.0.1:"), "never inspect a production queue in tests")
	rc := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = rc.Close() })
	queue, id := "source-rearm-"+uuid.NewString(), "source-trigger-"+uuid.NewString()
	client := asynq.NewClientFromRedisClient(rc)
	inspector := asynq.NewInspectorFromRedisClient(rc)
	payload, err := json.Marshal(sourceTrigger{
		TenantID: audit.TenantID, KnowledgeBaseID: audit.KBID, KnowledgeID: source.Plan.KnowledgeID,
		RecoveryPlanID: source.Plan.PlanID,
	})
	require.NoError(t, err)
	_, err = client.Enqueue(asynq.NewTask(types.TypeWikiIngest, payload),
		asynq.Queue(queue), asynq.TaskID(id), asynq.MaxRetry(0), asynq.Timeout(time.Hour))
	require.NoError(t, err)
	t.Cleanup(func() { _ = inspector.DeleteTask(queue, id) })
	require.NoError(t, inspector.ArchiveTask(queue, id))
	info, err := inspectZeroBudgetArchive(
		context.Background(), db, inspector, queue, id, source, audit.TenantID, audit.KBID)
	require.NoError(t, err)
	for _, mutate := range []func(*asynq.TaskInfo){
		func(info *asynq.TaskInfo) { info.State = asynq.TaskStateActive },
		func(info *asynq.TaskInfo) { info.Type = types.TypeWikiFinalize },
		func(info *asynq.TaskInfo) { info.MaxRetry = 1 },
		func(info *asynq.TaskInfo) { info.Payload = []byte(`{"tenant_id":999}`) },
	} {
		wrong := *info
		mutate(&wrong)
		require.Error(t, validateZeroBudgetArchive(&wrong, id, source, audit.TenantID, audit.KBID))
	}
	paid := *source
	paid.Plan.MaxModelCalls = 1
	require.Error(t, validateZeroBudgetArchive(info, id, &paid, audit.TenantID, audit.KBID))
	require.Error(t, validateZeroBudgetArchive(info, id, source, audit.TenantID+1, audit.KBID))
	stale := *source
	stale.Snapshot = strings.Repeat("0", 64)
	require.Error(t, rearmZeroBudgetArchive(context.Background(), db, audit, inspector, queue, &stale, info))
	archived, err := inspector.GetTaskInfo(queue, id)
	require.NoError(t, err)
	require.Equal(t, asynq.TaskStateArchived, archived.State, "refusals must leave the queue unchanged")
	callID := strings.ReplaceAll(uuid.NewString(), "-", "")
	metadata, err := json.Marshal(map[string]string{"recovery_plan_id": source.Plan.PlanID})
	require.NoError(t, err)
	require.NoError(t, db.Exec(`INSERT INTO physical_model_calls
 (physical_call_id,owner_instance_id,tenant_id,logical_operation_id,model_id,metadata,request_started_at)
 VALUES(?,?,?,?,?,CAST(? AS jsonb),CURRENT_TIMESTAMP)`,
		callID, callID, audit.TenantID, "synthetic-rearm-call", "fixture", string(metadata)).Error)
	_, err = inspectZeroBudgetArchive(
		context.Background(), db, inspector, queue, id, source, audit.TenantID, audit.KBID)
	require.Error(t, err, "an unresolved physical receipt must block rearming even with a zero budget")
	require.NoError(t, db.Exec("DELETE FROM physical_model_calls WHERE physical_call_id=?", callID).Error)
	backup := filepath.Join(t.TempDir(), "reviewed")
	require.NoError(t, writePrivate(backup, "source-and-trigger.json",
		map[string]any{"source": source, "trigger": info}))
	require.NoError(t, rearmZeroBudgetArchive(context.Background(), db, audit, inspector, queue, source, info))
	after, err := inspector.GetTaskInfo(queue, id)
	require.NoError(t, err)
	require.Equal(t, asynq.TaskStatePending, after.State)
	require.Equal(t, payload, after.Payload)
	require.Error(t, rearmZeroBudgetArchive(context.Background(), db, audit, inspector, queue, source, info),
		"an already admitted trigger must not be duplicated")
	current, err := preview(db, audit, source.Plan.KnowledgeID, source.Plan.Attempt, 0)
	require.NoError(t, err)
	require.Equal(t, source.Snapshot, current.Snapshot, "business rows and zero budget must remain unchanged")
}
