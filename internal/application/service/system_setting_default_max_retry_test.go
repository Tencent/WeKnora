package service

import (
	"context"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// defaultMaxRetrySettingRepo serves a fixed set of rows; a missing key resolves
// to nil so the service falls through to the environment.
type defaultMaxRetrySettingRepo struct {
	interfaces.SystemSettingRepository
	rows map[string]*types.SystemSetting
}

func (r *defaultMaxRetrySettingRepo) Get(_ context.Context, key string) (*types.SystemSetting, error) {
	return r.rows[key], nil
}

// resolveDefaultTaskMaxRetry mirrors router.ResolveDefaultTaskMaxRetry without
// importing that package (it imports this one).
func resolveDefaultTaskMaxRetry(t *testing.T, svc interfaces.SystemSettingService) int {
	t.Helper()
	return types.ResolveDefaultTaskMaxRetry(func(key, env string, fallback int) int {
		return int(svc.GetInt(context.Background(), key, env, int64(fallback)))
	})
}

func newDefaultMaxRetryService(rows map[string]*types.SystemSetting) *systemSettingService {
	return &systemSettingService{
		repo:  &defaultMaxRetrySettingRepo{rows: rows},
		cache: make(map[string]*types.SystemSetting),
	}
}

// The configured value arrives as text (env var / hand-edited row), so this
// table covers the whole ladder the resolver sees: legal 25 and 0, a negative
// value, a non-numeric value, and an unset variable.
func TestResolveDefaultTaskMaxRetryFromEnvironment(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want int
	}{
		{name: "explicit 25", env: "25", want: 25},
		{name: "zero means no retry", env: "0", want: 0},
		{name: "negative falls back", env: "-3", want: 25},
		{name: "non-numeric falls back", env: "abc", want: 25},
		{name: "empty falls back", env: "", want: 25},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("WEKNORA_TASK_DEFAULT_MAX_RETRY", tt.env)
			svc := newDefaultMaxRetryService(nil)
			if got := resolveDefaultTaskMaxRetry(t, svc); got != tt.want {
				t.Fatalf("resolved %d, want %d (env=%q)", got, tt.want, tt.env)
			}
		})
	}
}

func TestResolveDefaultTaskMaxRetryPrefersSettingOverEnvironment(t *testing.T) {
	t.Setenv("WEKNORA_TASK_DEFAULT_MAX_RETRY", "9")
	svc := newDefaultMaxRetryService(map[string]*types.SystemSetting{
		"asynq.default_max_retry": {Key: "asynq.default_max_retry", Value: types.JSON(`5`)},
	})

	if got := resolveDefaultTaskMaxRetry(t, svc); got != 5 {
		t.Fatalf("resolved %d, want 5 (setting must win over env=9)", got)
	}
}

// A row still carrying the registry default and no author is a bootstrap row:
// the resolver must ignore it so the environment variable can take effect.
// This exemption only applies to keys registered in the registry, which is why
// the key has to be there.
func TestResolveDefaultTaskMaxRetryIgnoresBootstrapDefaultRow(t *testing.T) {
	t.Setenv("WEKNORA_TASK_DEFAULT_MAX_RETRY", "9")
	svc := newDefaultMaxRetryService(map[string]*types.SystemSetting{
		"asynq.default_max_retry": {Key: "asynq.default_max_retry", Value: types.JSON(`25`)},
	})

	if got := resolveDefaultTaskMaxRetry(t, svc); got != 9 {
		t.Fatalf("resolved %d, want 9 (bootstrap default row must not shadow env)", got)
	}
}

func TestDefaultTaskMaxRetrySettingIsRegisteredAndAllowsZero(t *testing.T) {
	spec, ok := registry["asynq.default_max_retry"]
	if !ok {
		t.Fatal("asynq.default_max_retry is not registered: Update would reject it with unknown setting key")
	}
	if spec.Type != "int" {
		t.Fatalf("Type = %q, want int", spec.Type)
	}
	if spec.EnvName != "WEKNORA_TASK_DEFAULT_MAX_RETRY" {
		t.Fatalf("EnvName = %q, want WEKNORA_TASK_DEFAULT_MAX_RETRY", spec.EnvName)
	}
	if spec.Default != int64(types.DefaultTaskMaxRetry) {
		t.Fatalf("Default = %v, want %d", spec.Default, types.DefaultTaskMaxRetry)
	}
	if spec.RequiresRestart {
		t.Fatal("the key is read on every enqueue, so it must not require a restart")
	}
	// Unlike the pool concurrency keys, 0 is a legal value here.
	if err := validateRegistryEntry("asynq.default_max_retry", 0); err != nil {
		t.Fatalf("validateRegistryEntry(0) = %v, want nil", err)
	}
}
