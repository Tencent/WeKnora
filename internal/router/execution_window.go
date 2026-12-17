package router

import (
	"io"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/hibiken/asynq"
)

// Environment variables configuring the execution window — the daily
// time-of-day range in which LLM-heavy background stages are allowed to
// start. Empty WEKNORA_ENRICHMENT_WINDOW disables the feature (default).
const (
	EnvExecutionWindow       = "WEKNORA_ENRICHMENT_WINDOW"
	EnvExecutionWindowTZ     = "WEKNORA_ENRICHMENT_WINDOW_TZ"
	EnvExecutionWindowQueues = "WEKNORA_ENRICHMENT_WINDOW_QUEUES"
)

// DefaultExecutionWindowQueues are the queues deferred by default: the five
// LLM/VLM-heavy enrichment stages (summary, multimodal OCR/caption, graph
// extraction, question generation, wiki synthesis). Parsing, chunking and
// embedding (default / chat_attachment) and the post-process fan-out stay
// immediate so an uploaded document becomes searchable without waiting for
// the window.
var DefaultExecutionWindowQueues = []string{
	types.QueueSummary,
	types.QueueMultimodal,
	types.QueueGraph,
	types.QueueQuestion,
	types.QueueWiki,
}

// ExecutionWindowConfig is the parsed deployment-level configuration of the
// execution window. A zero value (nil Window) means the feature is off.
type ExecutionWindowConfig struct {
	Window *types.ExecutionWindow
	Queues map[string]struct{}
}

// Enabled reports whether the window is configured and constrains execution.
func (c *ExecutionWindowConfig) Enabled() bool {
	return c != nil && c.Window.Enabled()
}

// defersTaskType reports whether tasks of this type must respect the window.
// The queue is resolved through the single queue registry so task types and
// queues cannot drift apart.
func (c *ExecutionWindowConfig) defersTaskType(taskType string) bool {
	if c == nil || len(c.Queues) == 0 {
		return false
	}
	queue, ok := types.QueueForTaskType(taskType)
	if !ok {
		return false
	}
	_, ok = c.Queues[queue]
	return ok
}

// LoadExecutionWindowConfig reads the window settings from the environment.
// It never returns nil, and a malformed spec logs and leaves the feature
// disabled rather than failing the process: a typo must not take the
// deployment down.
func LoadExecutionWindowConfig() *ExecutionWindowConfig {
	cfg := &ExecutionWindowConfig{}
	spec := strings.TrimSpace(os.Getenv(EnvExecutionWindow))
	if spec == "" {
		return cfg
	}
	window, err := types.ParseExecutionWindow(spec, os.Getenv(EnvExecutionWindowTZ))
	if err != nil {
		log.Printf("[ExecutionWindow] ignoring %s=%q: %v", EnvExecutionWindow, spec, err)
		return cfg
	}
	queues := DefaultExecutionWindowQueues
	if raw := strings.TrimSpace(os.Getenv(EnvExecutionWindowQueues)); raw != "" {
		queues = nil
		for _, queue := range strings.Split(raw, ",") {
			if queue = strings.TrimSpace(queue); queue != "" {
				queues = append(queues, queue)
			}
		}
		if len(queues) == 0 {
			queues = DefaultExecutionWindowQueues
		}
	}
	cfg.Window = window
	cfg.Queues = make(map[string]struct{}, len(queues))
	for _, queue := range queues {
		cfg.Queues[queue] = struct{}{}
	}
	return cfg
}

// queueNames lists the deferred queues in declaration order, for the startup
// log line written by NewWindowedTaskEnqueuer.
func (c *ExecutionWindowConfig) queueNames() []string {
	ordered := append([]string{}, DefaultExecutionWindowQueues...)
	ordered = append(ordered, sortedQueueExtras(c.Queues, DefaultExecutionWindowQueues)...)
	names := make([]string, 0, len(c.Queues))
	for _, queue := range ordered {
		if _, ok := c.Queues[queue]; ok {
			names = append(names, queue)
		}
	}
	return names
}

// sortedQueueExtras returns the configured queues not present in defaults,
// sorted for a deterministic startup log line.
func sortedQueueExtras(queues map[string]struct{}, defaults []string) []string {
	known := make(map[string]struct{}, len(defaults))
	for _, queue := range defaults {
		known[queue] = struct{}{}
	}
	var extras []string
	for queue := range queues {
		if _, ok := known[queue]; !ok {
			extras = append(extras, queue)
		}
	}
	sort.Strings(extras)
	return extras
}

// WindowedEnqueuer defers tasks of the configured queues to the next opening
// of the execution window. Everything else — other queues, and any task
// enqueued while the window is already open — passes straight through.
//
// Deferral uses asynq's own scheduled state (ProcessAt): a scheduled task
// does not occupy a worker slot and is moved to pending by asynq's forwarder
// when due. Appending our ProcessAt last also overrides any earlier
// ProcessIn/ProcessAt the caller passed, which is what we want: a follow-up
// scheduled "in 10 seconds" at 14:00 should still wait for the window.
type WindowedEnqueuer struct {
	inner  interfaces.TaskEnqueuer
	config *ExecutionWindowConfig
	now    func() time.Time
}

// NewWindowedTaskEnqueuer wraps the asynq client with the execution window.
// When the window is disabled the inner enqueuer is returned unchanged.
func NewWindowedTaskEnqueuer(inner *asynq.Client, cfg *ExecutionWindowConfig) interfaces.TaskEnqueuer {
	if inner == nil || !cfg.Enabled() {
		return inner
	}
	log.Printf("[ExecutionWindow] deferring queues %v to %s", cfg.queueNames(), cfg.Window)
	return &WindowedEnqueuer{inner: inner, config: cfg, now: time.Now}
}

// Enqueue satisfies interfaces.TaskEnqueuer.
func (e *WindowedEnqueuer) Enqueue(task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	if task == nil || !e.config.defersTaskType(task.Type()) {
		return e.inner.Enqueue(task, opts...)
	}
	now := e.now()
	if e.config.Window.IsOpenAt(now) {
		return e.inner.Enqueue(task, opts...)
	}
	deferred := make([]asynq.Option, 0, len(opts)+1)
	deferred = append(deferred, opts...)
	deferred = append(deferred, asynq.ProcessAt(e.config.Window.NextOpen(now)))
	return e.inner.Enqueue(task, deferred...)
}

// Close forwards to the wrapped enqueuer so the ResourceCleaner hook still
// releases the Redis connection on shutdown.
func (e *WindowedEnqueuer) Close() error {
	if closer, ok := e.inner.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}
