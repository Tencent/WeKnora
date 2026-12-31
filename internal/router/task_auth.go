package router

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"slices"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/utils"
	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"gorm.io/gorm"
)

const taskSignatureHeader = "weknora-signature-v1"

// AsynqSigningKey is shared by task producers and workers.
type AsynqSigningKey []byte

// NewAsynqSigningKey loads the configured or persisted task signing key.
// Never replace an explicit misconfiguration with a new key.
func NewAsynqSigningKey(db *gorm.DB) (AsynqSigningKey, error) {
	if key := utils.SystemHMACKey(); len(key) > 0 {
		return key, nil
	}
	if os.Getenv("SYSTEM_SIGNING_KEY") != "" || os.Getenv("SYSTEM_AES_KEY") != "" {
		return nil, fmt.Errorf("invalid SYSTEM_SIGNING_KEY or SYSTEM_AES_KEY for Redis tasks")
	}
	return repository.LoadOrCreateTaskSigningKey(db)
}

// Sign the immutable delivery identity and the exact bytes consumed by the
// handler. Retry counters and execution times change on legitimate retries.
func taskMAC(key []byte, task *asynq.Task, id, queue string, maxRetry int) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "weknora:asynq:v1:%d:", maxRetry)
	field := func(s string) { _, _ = fmt.Fprintf(mac, "%d:%s", len(s), s) }
	field(task.Type())
	field(id)
	field(queue)
	for _, name := range slices.Sorted(maps.Keys(task.Headers())) {
		if name != taskSignatureHeader {
			field(name)
			field(task.Headers()[name])
		}
	}
	mac.Write([]byte("payload:"))
	mac.Write(task.Payload())
	return mac.Sum(nil)
}

// SignedTaskClient signs tasks before sending them to Redis.
type SignedTaskClient struct {
	client *asynq.Client
	key    []byte
}

// Close releases the Redis client.
func (c *SignedTaskClient) Close() error { return c.client.Close() }

// Enqueue signs and submits a task with the supplied options.
func (c *SignedTaskClient) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if task == nil || len(c.key) == 0 {
		return nil, fmt.Errorf("cannot sign task")
	}
	// Asynq normally generates the ID during Enqueue. Reserve it here so
	// that it too is authenticated, without changing Unique or TaskID options.
	resolved := resolveSyncTaskOptions(task, opts)
	all := slices.Concat(asynqTaskOptions(task), opts)
	if resolved.taskID == "" {
		resolved.taskID = uuid.NewString()
		all = append(all, asynq.TaskID(resolved.taskID))
	}
	headers := make(map[string]string, len(task.Headers())+1)
	maps.Copy(headers, task.Headers())
	signature := taskMAC(c.key, task, resolved.taskID, resolved.queue, resolved.maxRetry)
	headers[taskSignatureHeader] = hex.EncodeToString(signature)
	return c.client.Enqueue(asynq.NewTaskWithHeaders(task.Type(), task.Payload(), headers, all...))
}

func verifyTaskSignature(key []byte) asynq.MiddlewareFunc {
	return func(next asynq.Handler) asynq.Handler {
		return asynq.HandlerFunc(func(ctx context.Context, task *asynq.Task) error {
			id, hasID := asynq.GetTaskID(ctx)
			queue, hasQueue := asynq.GetQueueName(ctx)
			maxRetry, hasRetry := asynq.GetMaxRetry(ctx)
			signature, err := hex.DecodeString(task.Headers()[taskSignatureHeader])
			if len(key) == 0 || !hasID || !hasQueue || !hasRetry || err != nil || len(signature) != sha256.Size ||
				!hmac.Equal(signature, taskMAC(key, task, id, queue, maxRetry)) {
				return fmt.Errorf("missing or invalid task signature: %w", asynq.SkipRetry)
			}
			return next.ProcessTask(ctx, task)
		})
	}
}
