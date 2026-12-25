package types

import (
	"context"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
)

// System setting keys and environment fallbacks for the execution window.
// Resolution order is always DB override > environment variable > built-in
// default (see service.SystemSettingService).
const (
	ExecutionWindowScheduleSettingKey = "execution_window.schedule"
	ExecutionWindowTimezoneSettingKey = "execution_window.timezone"
	ExecutionWindowQueuesSettingKey   = "execution_window.queues"

	EnvExecutionWindow       = "WEKNORA_ENRICHMENT_WINDOW"
	EnvExecutionWindowTZ     = "WEKNORA_ENRICHMENT_WINDOW_TZ"
	EnvExecutionWindowQueues = "WEKNORA_ENRICHMENT_WINDOW_QUEUES"

	// DefaultExecutionWindowQueuesValue is the comma-separated default queue
	// list used as the system setting default and the environment fallback.
	DefaultExecutionWindowQueuesValue = QueueSummary + "," + QueueMultimodal + "," +
		QueueGraph + "," + QueueQuestion + "," + QueueWiki
)

// DefaultExecutionWindowQueues are the queues deferred by default: the five
// LLM/VLM-heavy enrichment stages (summary, multimodal OCR/caption, graph
// extraction, question generation, wiki synthesis). Parsing, chunking and
// embedding (default / chat_attachment) and the post-process fan-out stay
// immediate so an uploaded document becomes searchable without waiting for
// the window.
var DefaultExecutionWindowQueues = []string{
	QueueSummary,
	QueueMultimodal,
	QueueGraph,
	QueueQuestion,
	QueueWiki,
}

// ExecutionWindowConfig is the parsed effective configuration of the
// execution window. A zero value (nil Window) means the feature is off.
type ExecutionWindowConfig struct {
	Window *ExecutionWindow
	Queues map[string]struct{}
}

// Enabled reports whether the window is configured and constrains execution.
func (c *ExecutionWindowConfig) Enabled() bool {
	return c != nil && c.Window.Enabled()
}

// DefersTaskType reports whether tasks of this type must respect the window.
// The queue is resolved through the single queue registry so task types and
// queues cannot drift apart.
func (c *ExecutionWindowConfig) DefersTaskType(taskType string) bool {
	if !c.Enabled() || len(c.Queues) == 0 {
		return false
	}
	queue, ok := QueueForTaskType(taskType)
	if !ok {
		return false
	}
	_, ok = c.Queues[queue]
	return ok
}

// QueueNames lists the deferred queues sorted, for logging.
func (c *ExecutionWindowConfig) QueueNames() []string {
	if c == nil {
		return nil
	}
	names := make([]string, 0, len(c.Queues))
	for queue := range c.Queues {
		names = append(names, queue)
	}
	sort.Strings(names)
	return names
}

// ParseExecutionWindowQueues splits a comma-separated queue list. An empty or
// blank list returns the default enrichment queues.
func ParseExecutionWindowQueues(raw string) []string {
	queues := make([]string, 0, 5)
	for _, queue := range strings.Split(raw, ",") {
		if queue = strings.TrimSpace(queue); queue != "" {
			queues = append(queues, queue)
		}
	}
	if len(queues) == 0 {
		return append([]string(nil), DefaultExecutionWindowQueues...)
	}
	return queues
}

// ExecutionWindowSettingsReader is the subset of SystemSettingService the
// provider needs. Keeping the interface here lets types stay independent of
// the service package while preserving DB > ENV > default resolution.
type ExecutionWindowSettingsReader interface {
	GetString(ctx context.Context, key string, envName string, def string) string
}

// ExecutionWindowProvider resolves the live execution-window configuration
// from the system settings store. SystemSettingService caches settings in
// memory and invalidates them across replicas via Redis pubsub, so a value
// saved on the system administration page takes effect without a restart.
// Parsed configurations are cached by their raw settings tuple.
type ExecutionWindowProvider struct {
	settings ExecutionWindowSettingsReader

	mu          sync.Mutex
	rawKey      string
	cfg         *ExecutionWindowConfig
	initialized bool
}

// NewExecutionWindowProvider builds a provider backed by settings. A nil
// reader falls back to the environment variables, which keeps tests and
// Lite-mode wiring independent of the settings service.
func NewExecutionWindowProvider(settings ExecutionWindowSettingsReader) *ExecutionWindowProvider {
	return &ExecutionWindowProvider{settings: settings}
}

// Current returns the effective configuration at this moment. It never
// returns nil, and malformed values leave the feature disabled while logging
// the reason once per distinct input.
func (p *ExecutionWindowProvider) Current(ctx context.Context) *ExecutionWindowConfig {
	if p == nil {
		return &ExecutionWindowConfig{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	schedule, timezone, queuesRaw := p.read(ctx)
	key := schedule + "\x00" + timezone + "\x00" + queuesRaw

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.initialized && p.rawKey == key {
		return p.cfg
	}
	p.initialized = true
	p.rawKey = key

	window, err := ParseExecutionWindow(schedule, timezone)
	if err != nil {
		log.Printf("[ExecutionWindow] ignoring invalid configuration (window=%q, tz=%q): %v",
			schedule, timezone, err)
		p.cfg = &ExecutionWindowConfig{}
		return p.cfg
	}
	queues := ParseExecutionWindowQueues(queuesRaw)
	set := make(map[string]struct{}, len(queues))
	for _, queue := range queues {
		set[queue] = struct{}{}
	}
	p.cfg = &ExecutionWindowConfig{Window: window, Queues: set}
	if p.cfg.Enabled() {
		log.Printf("[ExecutionWindow] deferring queues %v to %s", p.cfg.QueueNames(), window)
	} else {
		log.Printf("[ExecutionWindow] disabled")
	}
	return p.cfg
}

func (p *ExecutionWindowProvider) read(ctx context.Context) (schedule, timezone, queues string) {
	if p.settings == nil {
		schedule = os.Getenv(EnvExecutionWindow)
		timezone = os.Getenv(EnvExecutionWindowTZ)
		queues = os.Getenv(EnvExecutionWindowQueues)
		if strings.TrimSpace(queues) == "" {
			queues = DefaultExecutionWindowQueuesValue
		}
		return schedule, timezone, queues
	}
	schedule = p.settings.GetString(ctx, ExecutionWindowScheduleSettingKey, EnvExecutionWindow, "")
	timezone = p.settings.GetString(ctx, ExecutionWindowTimezoneSettingKey, EnvExecutionWindowTZ, "")
	queues = p.settings.GetString(
		ctx, ExecutionWindowQueuesSettingKey, EnvExecutionWindowQueues, DefaultExecutionWindowQueuesValue,
	)
	return schedule, timezone, queues
}
