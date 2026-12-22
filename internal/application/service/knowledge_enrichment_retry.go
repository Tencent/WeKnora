package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/Tencent/WeKnora/internal/application/service/retriever"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

// Summary and question tasks call the LLM first and index its output last.
// Before these helpers, an index failure replayed the whole task, paying for
// the LLM again on every retry even when the provider rejection was permanent.

// isTerminalTaskExit reports whether asynq will not run the task again after
// it returns returnedErr: either this is the final attempt or the handler
// asked asynq to skip the remaining retries. Enrichment handlers drain their
// finalizing slot only on a terminal exit, so a SkipRetry on an early attempt
// must count as terminal or the document stays in "finalizing".
func isTerminalTaskExit(ctx context.Context, returnedErr error) bool {
	return isFinalAsynqAttempt(ctx) || errors.Is(returnedErr, asynq.SkipRetry)
}

// isTaskRedelivery reports whether this run is a retry of a task that already
// ran at least once. Only then can output stored by this task's earlier run be
// reused; a fresh task (a new parse attempt or a config-driven rebuild) must
// generate again.
func isTaskRedelivery(ctx context.Context) bool {
	if retried, ok := asynq.GetRetryCount(ctx); ok {
		return retried > 0
	}
	retried, _, ok := types.TaskRetryMetadataFromContext(ctx)
	return ok && retried > 0
}

// stopRetryOnPermanentEmbedding wraps an index error with asynq.SkipRetry when
// the embedding provider rejected the request permanently (bad key, missing or
// retired model). Replaying cannot succeed until the configuration changes.
func stopRetryOnPermanentEmbedding(indexErr error) error {
	if errors.Is(indexErr, retriever.ErrPermanentEmbedding) {
		return fmt.Errorf("%w: %w", asynq.SkipRetry, indexErr)
	}
	return indexErr
}
