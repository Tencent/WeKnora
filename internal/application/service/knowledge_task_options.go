package service

import (
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

func documentProcessTaskOptions(cfg *config.Config, extra ...asynq.Option) []asynq.Option {
	// No MaxRetry here: the deployment-level default is injected at enqueue
	// time, keyed by task type, so asynq.default_max_retry can change how many
	// times a failed parse runs. A literal here would outrank that setting.
	opts := []asynq.Option{
		asynq.Queue(types.QueueDefault),
		asynq.Timeout(config.DocumentProcessTimeout(cfg)),
	}
	opts = append(opts, extra...)
	return opts
}

func knowledgePostProcessTaskOptions() []asynq.Option {
	// No MaxRetry here, for the same reason as documentProcessTaskOptions.
	return []asynq.Option{
		asynq.Queue(types.QueuePostProcess),
		asynq.Timeout(30 * time.Minute),
	}
}
