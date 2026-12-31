package router

import (
	"encoding/hex"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/migrations"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func persistedTaskKeys(t *testing.T) (AsynqSigningKey, AsynqSigningKey) {
	t.Helper()
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "")
	path := filepath.Join(t.TempDir(), "tasks.db")
	open := func() *gorm.DB {
		db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
		require.NoError(t, err)
		conn, err := db.DB()
		require.NoError(t, err)
		t.Cleanup(func() { _ = conn.Close() })
		return db
	}
	db := open()
	migration, err := migrations.SQLiteFS.ReadFile("sqlite/000062_asynq_signing_key.up.sql")
	require.NoError(t, err)
	require.NoError(t, db.Exec(string(migration)).Error)
	producer, err := NewAsynqSigningKey(db)
	require.NoError(t, err)
	require.Len(t, producer, 32)
	worker, err := NewAsynqSigningKey(open())
	require.NoError(t, err)
	require.Equal(t, producer, worker)
	return producer, worker
}

func TestTaskSigningKeyConfiguration(t *testing.T) {
	t.Setenv("SYSTEM_SIGNING_KEY", "")
	t.Setenv("SYSTEM_AES_KEY", "0123456789abcdef0123456789abcdef")
	key, err := NewAsynqSigningKey(nil)
	require.NoError(t, err)
	require.Equal(t, "0123456789abcdef0123456789abcdef", string(key))
	t.Setenv("SYSTEM_SIGNING_KEY", "invalid")
	_, err = NewAsynqSigningKey(nil)
	require.Error(t, err)
	_, err = RunAsynqServer(AsynqTaskParams{})
	require.Error(t, err)
	_, err = NewAsyncqClient(nil)
	require.Error(t, err)
}

func TestTaskSignatureBindsDeliveryAndPreservesOptions(t *testing.T) {
	mini := miniredis.RunT(t)
	key := AsynqSigningKey("task-auth-test-key")
	client := testAsynqClient(t, mini.Addr(), key)
	task := asynq.NewTaskWithHeaders("example", []byte("data"), map[string]string{"trace": "demo"},
		asynq.Queue("initial"), asynq.TaskID("initial"), asynq.MaxRetry(5), asynq.Timeout(time.Hour))
	info, err := client.Enqueue(task, asynq.TaskID("final"), asynq.Queue("queue"), asynq.MaxRetry(1))
	require.NoError(t, err)
	require.Equal(t, "final", info.ID)
	require.Equal(t, "queue", info.Queue)
	require.Equal(t, 1, info.MaxRetry)
	require.Equal(t, time.Hour, info.Timeout)
	require.Equal(t, "demo", info.Headers["trace"])
	require.NotContains(t, task.Headers(), taskSignatureHeader)
	sig, err := hex.DecodeString(info.Headers[taskSignatureHeader])
	require.NoError(t, err)
	require.Equal(t, sig, taskMAC(key, task, "final", "queue", 1))
	require.NotEqual(t, sig, taskMAC(key, task, "another", "queue", 1))
	require.NotEqual(t, sig, taskMAC(key, task, "final", "another", 1))
	require.NotEqual(t, sig, taskMAC(key, task, "final", "queue", 2))
	for _, changed := range []*asynq.Task{
		asynq.NewTaskWithHeaders("different", task.Payload(), info.Headers),
		asynq.NewTaskWithHeaders(task.Type(), []byte("changed"), info.Headers),
		asynq.NewTask(task.Type(), task.Payload()),
	} {
		require.NotEqual(t, sig, taskMAC(key, changed, "final", "queue", 1))
	}
}
