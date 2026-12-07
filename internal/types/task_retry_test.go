package types

import "testing"

func TestResolveDefaultTaskMaxRetry(t *testing.T) {
	tests := []struct {
		name     string
		resolved int
		want     int
	}{
		{name: "unconfigured keeps the asynq default", resolved: DefaultTaskMaxRetry, want: DefaultTaskMaxRetry},
		// 0 must survive: it is the "run once, archive on first failure" value.
		// ResolveWorkerPoolConcurrency's >=1 clamp would turn it into 25.
		{name: "zero is legal", resolved: 0, want: 0},
		{name: "positive value is honoured", resolved: 5, want: 5},
		// GetInt already answers with the fallback for an empty or unparsable
		// value, so the resolver only has to reject negatives itself.
		{name: "negative falls back", resolved: -3, want: DefaultTaskMaxRetry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ResolveDefaultTaskMaxRetry(func(string, string, int) int { return tt.resolved })
			if got != tt.want {
				t.Fatalf("ResolveDefaultTaskMaxRetry(%d) = %d, want %d", tt.resolved, got, tt.want)
			}
		})
	}
}

func TestResolveDefaultTaskMaxRetryReadsSettingKeyAndEnv(t *testing.T) {
	var gotKey, gotEnv string
	got := ResolveDefaultTaskMaxRetry(func(key, env string, fallback int) int {
		gotKey, gotEnv = key, env
		return fallback
	})
	if gotKey != "asynq.default_max_retry" || gotEnv != "WEKNORA_TASK_DEFAULT_MAX_RETRY" {
		t.Fatalf("resolver read key=%q env=%q, want asynq.default_max_retry / WEKNORA_TASK_DEFAULT_MAX_RETRY",
			gotKey, gotEnv)
	}
	if got != DefaultTaskMaxRetry {
		t.Fatalf("resolved = %d, want %d", got, DefaultTaskMaxRetry)
	}
}

func TestResolveDefaultTaskMaxRetryWithoutReader(t *testing.T) {
	if got := ResolveDefaultTaskMaxRetry(nil); got != DefaultTaskMaxRetry {
		t.Fatalf("ResolveDefaultTaskMaxRetry(nil) = %d, want %d", got, DefaultTaskMaxRetry)
	}
}
