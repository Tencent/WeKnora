package router

import (
	"context"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/application/service"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"go.uber.org/dig"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// Force the worker deadline outside Process, where handler middleware cannot
// finalize the attachment before Asynq archives the task.
func TestTemporaryDocumentWorkerFailure(t *testing.T) {
	for name, constructor := range map[string]any{"core": NewCoreAsynqServer, "shared": NewSharedAsynqServer} {
		t.Run(name, func(t *testing.T) {
			testTemporaryDocumentWorkerFailure(t, constructor)
		})
	}
}

func testTemporaryDocumentWorkerFailure(t *testing.T, constructor any) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&types.TemporaryDocument{}))
	repo := repository.NewTemporaryDocumentRepository(db)
	require.NoError(t, repo.Create(t.Context(), &types.TemporaryDocument{
		ID: "doc", TenantID: 7, Status: types.TemporaryDocumentStatusProcessing,
	}))

	t.Setenv("REDIS_ADDR", miniredis.RunT(t).Addr())
	for _, key := range []string{"REDIS_USERNAME", "REDIS_PASSWORD", "REDIS_DB", "REDIS_USE_TLS"} {
		t.Setenv(key, "")
	}
	container := dig.New()
	require.NoError(t, container.Provide(func() interfaces.SystemSettingService { return nil }))
	require.NoError(t, container.Provide(func() interfaces.TemporaryDocumentService {
		return service.NewTemporaryDocumentService(repo, nil, nil, nil, nil, nil, nil, nil, nil)
	}))
	require.NoError(t, container.Provide(constructor))
	var server *asynq.Server
	require.NoError(t, container.Invoke(func(s *asynq.Server) { server = s }))
	client := asynq.NewClient(getAsynqRedisClientOpt())
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	inspector := asynq.NewInspector(getAsynqRedisClientOpt())
	t.Cleanup(func() { require.NoError(t, inspector.Close()) })
	task := asynq.NewTask(types.TypeTemporaryDocumentProcess, []byte(`{"tenant_id":7,"document_id":"doc"}`))
	info, err := client.Enqueue(task,
		asynq.Queue(types.QueueChatAttachment), asynq.MaxRetry(0), asynq.Timeout(time.Second))
	require.NoError(t, err)
	require.NoError(t, server.Start(asynq.HandlerFunc(func(ctx context.Context, _ *asynq.Task) error {
		<-ctx.Done()
		return ctx.Err()
	})))
	defer server.Shutdown()
	require.Eventually(t, func() bool {
		got, err := inspector.GetTaskInfo(info.Queue, info.ID)
		return err == nil && got.State == asynq.TaskStateArchived
	}, 5*time.Second, 20*time.Millisecond)
	doc, err := repo.GetByID(t.Context(), 7, "doc")
	require.NoError(t, err)
	require.Equal(t, types.TemporaryDocumentStatusFailed, doc.Status)
	require.NotEmpty(t, doc.ErrorMessage)
}
