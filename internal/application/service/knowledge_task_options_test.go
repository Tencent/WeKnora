package service

import (
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/config"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func parseDocumentProcessOpts(t *testing.T, opts []asynq.Option) (queue string, timeout time.Duration, maxRetry *int) {
	t.Helper()
	for _, opt := range opts {
		switch opt.Type() {
		case asynq.QueueOpt:
			queue, _ = opt.Value().(string)
		case asynq.TimeoutOpt:
			timeout, _ = opt.Value().(time.Duration)
		case asynq.MaxRetryOpt:
			n, _ := opt.Value().(int)
			maxRetry = &n
		default:
			t.Fatalf("unexpected asynq option type %v", opt.Type())
		}
	}
	return queue, timeout, maxRetry
}

func TestDocumentProcessTaskOptions_defaults(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		cfg  *config.Config
	}{
		{"nil config", nil},
		{"nil knowledge base", &config.Config{}},
		{"zero timeout", &config.Config{KnowledgeBase: &config.KnowledgeBaseConfig{}}},
		{"negative timeout", &config.Config{
			KnowledgeBase: &config.KnowledgeBaseConfig{DocumentProcessTimeout: -time.Minute},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			opts := documentProcessTaskOptions(tc.cfg, "kb")
			queue, timeout, maxRetry := parseDocumentProcessOpts(t, opts)
			assert.Equal(t, types.QueueDefault, queue)
			assert.Equal(t, config.DefaultDocumentProcessTimeout, timeout)
			require.NotNil(t, maxRetry)
			assert.Equal(t, 3, *maxRetry)
		})
	}
}

func TestDocumentProcessTaskOptions_configuredTimeout(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{
		KnowledgeBase: &config.KnowledgeBaseConfig{
			DocumentProcessTimeout: 90 * time.Minute,
		},
	}
	opts := documentProcessTaskOptions(cfg, "kb")
	queue, timeout, maxRetry := parseDocumentProcessOpts(t, opts)
	assert.Equal(t, types.QueueDefault, queue)
	assert.Equal(t, 90*time.Minute, timeout)
	require.NotNil(t, maxRetry)
	assert.Equal(t, 3, *maxRetry)
}

func TestDocumentProcessTaskOptionsOnlyExtendSelectedKB(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{KnowledgeBase: &config.KnowledgeBaseConfig{
		DocumentProcessTimeout: 2 * time.Hour,
		DocumentProcessTimeoutByKB: map[string]time.Duration{
			"large": 6 * time.Hour, "short": time.Hour, "disabled": -time.Hour, "": 8 * time.Hour,
		},
	}}
	for _, kbID := range []string{"large", "short", "disabled", "other", ""} {
		want := 2 * time.Hour
		if kbID == "large" {
			want = 6 * time.Hour
		}
		queue, timeout, retries := parseDocumentProcessOpts(t, documentProcessTaskOptions(cfg, kbID))
		assert.Equal(t, types.QueueDefault, queue)
		assert.Equal(t, want, timeout, "kb=%q", kbID)
		require.NotNil(t, retries)
		assert.Equal(t, 3, *retries)
	}
}

func TestDocumentProcessTaskOptions_extraMaxRetry(t *testing.T) {
	t.Parallel()
	opts := documentProcessTaskOptions(nil, "kb", asynq.MaxRetry(3))
	queue, timeout, maxRetry := parseDocumentProcessOpts(t, opts)
	assert.Equal(t, types.QueueDefault, queue)
	assert.Equal(t, config.DefaultDocumentProcessTimeout, timeout)
	require.NotNil(t, maxRetry)
	assert.Equal(t, 3, *maxRetry)
}

func TestKnowledgePostProcessTaskOptionsUseDedicatedQueue(t *testing.T) {
	t.Parallel()
	queue, timeout, maxRetry := parseDocumentProcessOpts(t, knowledgePostProcessTaskOptions())
	assert.Equal(t, types.QueuePostProcess, queue)
	assert.Equal(t, 30*time.Minute, timeout)
	require.NotNil(t, maxRetry)
	assert.Equal(t, 3, *maxRetry)
}
